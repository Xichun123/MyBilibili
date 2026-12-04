package webdav

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"mybilibili/internal/library"
)

const syncFileName = "mybilibili-sync.json"

// SyncResult 汇总单次 WebDAV 同步/上传/恢复的结果，用于界面清晰反馈。
type SyncResult struct {
	Playlists    int
	Favorites    int
	History      int
	LyricOffsets int
	RemoteFound  bool
	SyncedAt     time.Time
}

// Summary 生成适合直接展示给用户的简短中文摘要。
func (r SyncResult) Summary(action string) string {
	return fmt.Sprintf("%s完成：歌单 %d 个 · 喜欢 %d 首 · 歌词偏移 %d 条",
		action, r.Playlists, r.Favorites, r.LyricOffsets)
}

// Client 是基于标准 HTTP 的轻量级 WebDAV 客户端，兼容坚果云、Alist/OpenList、Nextcloud、群晖 NAS 与 Caddy WebDAV。
type Client struct {
	cfg  library.WebDAVConfig
	http *http.Client
}

// NewClient 根据配置构造 WebDAV 客户端。
func NewClient(cfg library.WebDAVConfig) (*Client, error) {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		return nil, errors.New("请先填写 WebDAV 服务器地址")
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("WebDAV 服务器地址格式无效，需以 http:// 或 https:// 开头")
	}
	cfg.Endpoint = strings.TrimRight(endpoint, "/")
	cfg.RemoteDir = cfg.NormalizedRemoteDir()

	httpClient := &http.Client{
		Timeout: 25 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("重定向次数过多")
			}
			// 同主机重定向时保留 Basic Auth（常见于目录斜杠规范化重定向）
			if len(via) > 0 && req.URL.Host == via[0].URL.Host {
				if auth := via[0].Header.Get("Authorization"); auth != "" {
					req.Header.Set("Authorization", auth)
				}
			}
			return nil
		},
	}
	return &Client{
		cfg:  cfg,
		http: httpClient,
	}, nil
}

func (c *Client) buildURL(relPath string) string {
	base := strings.TrimRight(c.cfg.Endpoint, "/")
	rel := strings.Trim(relPath, "/")
	if rel == "" {
		return base + "/"
	}
	parts := strings.Split(rel, "/")
	escaped := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			continue
		}
		escaped = append(escaped, url.PathEscape(p))
	}
	if len(escaped) == 0 {
		return base + "/"
	}
	return base + "/" + strings.Join(escaped, "/")
}

func (c *Client) syncFileURL() string {
	dir := strings.Trim(c.cfg.RemoteDir, "/")
	if dir == "" {
		return c.buildURL(syncFileName)
	}
	return c.buildURL(dir + "/" + syncFileName)
}

func (c *Client) newRequest(ctx context.Context, method, targetURL string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, targetURL, body)
	if err != nil {
		return nil, err
	}
	if c.cfg.Username != "" || c.cfg.Password != "" {
		req.SetBasicAuth(c.cfg.Username, c.cfg.Password)
	}
	req.Header.Set("User-Agent", "MyBilibili-WebDAV/1.0")
	return req, nil
}

func mapStatusError(status int, action string) error {
	switch status {
	case http.StatusUnauthorized:
		return errors.New("认证失败（401）：请检查用户名或应用专用密码")
	case http.StatusForbidden:
		return errors.New("无访问权限（403）：请检查账号权限或远端目录设置")
	case http.StatusNotFound:
		return fmt.Errorf("%s失败（404）：远端路径不存在", action)
	case http.StatusConflict:
		return fmt.Errorf("%s失败（409）：父级目录不存在或发生冲突", action)
	default:
		return fmt.Errorf("%s失败：服务器返回 HTTP %d", action, status)
	}
}

// TestConnection 校验服务器连通性与账号鉴权（优先 PROPFIND Depth:0，不支持时回退 OPTIONS）。
func (c *Client) TestConnection(ctx context.Context) error {
	target := c.buildURL("")
	req, err := c.newRequest(ctx, "PROPFIND", target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Depth", "0")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("连接服务器失败：%w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8<<10))
	resp.Body.Close()

	if resp.StatusCode == http.StatusMultiStatus || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented {
		optReq, err := c.newRequest(ctx, http.MethodOptions, target, nil)
		if err != nil {
			return err
		}
		optResp, err := c.http.Do(optReq)
		if err != nil {
			return fmt.Errorf("连接服务器失败：%w", err)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(optResp.Body, 4<<10))
		optResp.Body.Close()
		if optResp.StatusCode >= 200 && optResp.StatusCode < 300 {
			return nil
		}
		return mapStatusError(optResp.StatusCode, "连接测试")
	}
	return mapStatusError(resp.StatusCode, "连接测试")
}

// EnsureDir 逐级创建远端同步目录（兼容已存在目录返回 405/200/204/301）。
func (c *Client) EnsureDir(ctx context.Context) error {
	dir := strings.Trim(c.cfg.RemoteDir, "/")
	if dir == "" {
		return nil
	}
	parts := strings.Split(dir, "/")
	cur := ""
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			continue
		}
		if cur == "" {
			cur = p
		} else {
			cur = cur + "/" + p
		}
		req, err := c.newRequest(ctx, "MKCOL", c.buildURL(cur), nil)
		if err != nil {
			return err
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return fmt.Errorf("创建远端目录失败：%w", err)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		resp.Body.Close()

		switch resp.StatusCode {
		case http.StatusCreated, http.StatusOK, http.StatusNoContent,
			http.StatusMethodNotAllowed, http.StatusMovedPermanently, http.StatusFound:
			continue
		default:
			// 部分服务器对已存在目录返回 409 或 403，再用 PROPFIND 确认是否已存在
			if resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusForbidden {
				if c.dirExists(ctx, cur) {
					continue
				}
			}
			return mapStatusError(resp.StatusCode, "创建远端目录")
		}
	}
	return nil
}

func (c *Client) dirExists(ctx context.Context, relDir string) bool {
	req, err := c.newRequest(ctx, "PROPFIND", c.buildURL(relDir), nil)
	if err != nil {
		return false
	}
	req.Header.Set("Depth", "0")
	resp, err := c.http.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	resp.Body.Close()
	return resp.StatusCode == http.StatusMultiStatus || (resp.StatusCode >= 200 && resp.StatusCode < 300)
}

// Download 拉取云端曲库快照；若远端尚未存在备份文件，返回 (zero, false, nil)。
func (c *Client) Download(ctx context.Context) (library.SyncPayload, bool, error) {
	req, err := c.newRequest(ctx, http.MethodGet, c.syncFileURL(), nil)
	if err != nil {
		return library.SyncPayload{}, false, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return library.SyncPayload{}, false, fmt.Errorf("拉取云端备份失败：%w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return library.SyncPayload{}, false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return library.SyncPayload{}, false, mapStatusError(resp.StatusCode, "读取云端备份")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return library.SyncPayload{}, false, fmt.Errorf("读取云端响应失败：%w", err)
	}
	var payload library.SyncPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return library.SyncPayload{}, false, fmt.Errorf("云端备份文件格式无效：%w", err)
	}
	return payload, true, nil
}

// Upload 将曲库快照写入云端 WebDAV（自动补建目录）。
func (c *Client) Upload(ctx context.Context, payload library.SyncPayload) error {
	if err := c.EnsureDir(ctx); err != nil {
		return err
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	req, err := c.newRequest(ctx, http.MethodPut, c.syncFileURL(), bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.ContentLength = int64(len(data))

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("上传云端备份失败：%w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return mapStatusError(resp.StatusCode, "上传云端备份")
}

// Sync 执行双向智能合并同步：拉取云端 -> 按时间戳与删除墓碑合并 -> 写入本地 -> 回传云端。
func (c *Client) Sync(ctx context.Context, store *library.Store) (SyncResult, error) {
	remote, found, err := c.Download(ctx)
	if err != nil {
		return SyncResult{}, err
	}
	var merged library.SyncPayload
	if found {
		merged, err = store.MergeAndApplyRemote(remote)
		if err != nil {
			return SyncResult{}, fmt.Errorf("保存本地合并结果失败：%w", err)
		}
	} else {
		merged = store.ExportSyncPayload()
	}
	if err := c.Upload(ctx, merged); err != nil {
		return SyncResult{}, err
	}
	now := time.Now().UTC()
	_ = store.MarkWebDAVSynced(now)
	return SyncResult{
		Playlists:    len(merged.Playlists),
		Favorites:    len(merged.Favorites),
		History:      len(merged.History),
		LyricOffsets: len(merged.LyricOffsets),
		RemoteFound:  found,
		SyncedAt:     now,
	}, nil
}

// Push 将当前本地曲库直接上传覆盖云端备份。
func (c *Client) Push(ctx context.Context, store *library.Store) (SyncResult, error) {
	payload := store.ExportSyncPayload()
	if err := c.Upload(ctx, payload); err != nil {
		return SyncResult{}, err
	}
	now := time.Now().UTC()
	_ = store.MarkWebDAVSynced(now)
	return SyncResult{
		Playlists:    len(payload.Playlists),
		Favorites:    len(payload.Favorites),
		History:      len(payload.History),
		LyricOffsets: len(payload.LyricOffsets),
		RemoteFound:  true,
		SyncedAt:     now,
	}, nil
}

// Pull 从云端拉取备份并覆盖本地曲库（保留本地 B 站登录态与界面设置）。
func (c *Client) Pull(ctx context.Context, store *library.Store) (SyncResult, error) {
	remote, found, err := c.Download(ctx)
	if err != nil {
		return SyncResult{}, err
	}
	if !found {
		return SyncResult{}, errors.New("云端尚未找到备份文件，请先上传或执行双向同步")
	}
	if err := store.ApplySyncPayload(remote); err != nil {
		return SyncResult{}, fmt.Errorf("应用云端曲库失败：%w", err)
	}
	now := time.Now().UTC()
	_ = store.MarkWebDAVSynced(now)
	return SyncResult{
		Playlists:    len(remote.Playlists),
		Favorites:    len(remote.Favorites),
		History:      len(remote.History),
		LyricOffsets: len(remote.LyricOffsets),
		RemoteFound:  true,
		SyncedAt:     now,
	}, nil
}
