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

	"github.com/egoist/mygo/netproxy"

	"mybilibili/internal/diag"
	"mybilibili/internal/library"
)

const (
	syncFileName    = "mybilibili-sync.json"
	maxSyncAttempts = 4
)

var errPreconditionFailed = errors.New("云端备份在同步期间被其他设备更新")

// SyncResult 汇总单次 WebDAV 同步/上传/恢复的结果，用于界面清晰反馈。
type SyncResult struct {
	Playlists          int
	Favorites          int
	History            int
	TrackMetaOverrides int
	LyricOffsets       int
	RemoteFound        bool
	SyncedAt           time.Time
}

// Summary 生成适合直接展示给用户的简短中文摘要。
func (r SyncResult) Summary(action string) string {
	return fmt.Sprintf("%s完成：歌单 %d 个 · 喜欢 %d 首 · 自定义歌名 %d 条 · 歌词偏移 %d 条",
		action, r.Playlists, r.Favorites, r.TrackMetaOverrides, r.LyricOffsets)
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
		Transport: netproxy.Transport(),
		Timeout:   25 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("重定向次数过多")
			}
			// 跨主机或协议变更（如 https -> http 降级）重定向时显式剥离 Basic Auth，
			// 避免被 Go 的同域子域自动复制或协议降级泄露凭据；同源同协议时保留（常见于目录斜杠规范化）。
			if len(via) > 0 {
				if req.URL.Scheme != via[0].URL.Scheme || !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
					req.Header.Del("Authorization")
					return nil
				}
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
	payload, found, _, err := c.downloadWithETag(ctx)
	return payload, found, err
}

func (c *Client) downloadWithETag(ctx context.Context) (library.SyncPayload, bool, string, error) {
	req, err := c.newRequest(ctx, http.MethodGet, c.syncFileURL(), nil)
	if err != nil {
		return library.SyncPayload{}, false, "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return library.SyncPayload{}, false, "", fmt.Errorf("拉取云端备份失败：%w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return library.SyncPayload{}, false, "", nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return library.SyncPayload{}, false, "", mapStatusError(resp.StatusCode, "读取云端备份")
	}
	etag := strings.TrimSpace(resp.Header.Get("ETag"))
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return library.SyncPayload{}, false, "", fmt.Errorf("读取云端响应失败：%w", err)
	}
	var payload library.SyncPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return library.SyncPayload{}, false, "", fmt.Errorf("云端备份文件格式无效：%w", err)
	}
	return payload, true, etag, nil
}

// Upload 将曲库快照写入云端 WebDAV（自动补建目录）。
func (c *Client) Upload(ctx context.Context, payload library.SyncPayload) error {
	return c.uploadConditional(ctx, payload, "", false)
}

func (c *Client) uploadConditional(ctx context.Context, payload library.SyncPayload, ifMatch string, ifNoneMatch bool) error {
	if err := c.EnsureDir(ctx); err != nil {
		return err
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}

	doPut := func(useCond bool) (*http.Response, error) {
		req, err := c.newRequest(ctx, http.MethodPut, c.syncFileURL(), bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		req.ContentLength = int64(len(data))
		if useCond {
			if ifNoneMatch {
				req.Header.Set("If-None-Match", "*")
			} else if ifMatch != "" {
				req.Header.Set("If-Match", ifMatch)
			}
		}
		return c.http.Do(req)
	}

	hasCond := ifNoneMatch || ifMatch != ""
	resp, err := doPut(hasCond)
	if err != nil {
		return fmt.Errorf("上传云端备份失败：%w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	resp.Body.Close()

	if resp.StatusCode == http.StatusPreconditionFailed {
		return errPreconditionFailed
	}
	// 部分非标准 WebDAV 后端不支持 If-Match / If-None-Match 而返回 400/501，自动降级为普通 PUT 一次
	if hasCond && (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotImplemented) {
		diag.Logger("webdav").Warn("conditional_put_fallback", "status", resp.StatusCode, "endpoint", c.cfg.Endpoint)
		// 降级前先核对远端 ETag：若期间已被其他设备改写（或条件不满足），必须返回冲突，
		// 不能无条件 PUT 静默覆盖。仅当远端仍与条件一致时才允许降级写入。
		_, found, remoteETag, err := c.downloadWithETag(ctx)
		if err != nil {
			return err
		}
		if ifNoneMatch && found {
			return errPreconditionFailed
		}
		if !ifNoneMatch && ifMatch != "" && (!found || strings.TrimSpace(remoteETag) != strings.TrimSpace(ifMatch)) {
			return errPreconditionFailed
		}
		resp2, err := doPut(false)
		if err != nil {
			return fmt.Errorf("上传云端备份失败：%w", err)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp2.Body, 4<<10))
		resp2.Body.Close()
		if resp2.StatusCode >= 200 && resp2.StatusCode < 300 {
			return nil
		}
		return mapStatusError(resp2.StatusCode, "上传云端备份")
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return mapStatusError(resp.StatusCode, "上传云端备份")
}

// Sync 执行无覆盖双向智能合并同步：
// 拉取云端与 ETag -> 按单曲增删时间戳合并并落盘 -> 若内容有变化则携带 If-Match/If-None-Match 条件回传；
// 若上传瞬间遇 412（被其他设备并发抢写），自动重新拉取、再次无损合并并重试，彻底杜绝并发覆盖。
func (c *Client) Sync(ctx context.Context, store *library.Store) (SyncResult, error) {
	dlog := diag.Logger("webdav")
	for attempt := 0; attempt < maxSyncAttempts; attempt++ {
		remote, found, etag, err := c.downloadWithETag(ctx)
		if err != nil {
			dlog.Warn("sync_download_failed", "attempt", attempt+1, "endpoint", c.cfg.Endpoint, "err", err)
			return SyncResult{}, err
		}
		var merged library.SyncPayload
		if found {
			merged, err = store.MergeAndApplyRemote(remote)
			if err != nil {
				dlog.Error("sync_local_merge_failed", "attempt", attempt+1, "err", err)
				return SyncResult{}, fmt.Errorf("保存本地合并结果失败：%w", err)
			}
		} else {
			merged = store.ExportSyncPayload()
		}

		// 云端已有完全等价的内容时跳过冗余 PUT，减少坚果云等网盘的写入限流压力
		needUpload := !found || !library.SyncPayloadsEqual(merged, remote)
		if needUpload {
			err = c.uploadConditional(ctx, merged, etag, !found)
			if errors.Is(err, errPreconditionFailed) {
				// 其他设备并发写入导致 ETag 过期，进入下一轮重新拉取并无损再合并
				dlog.Warn("sync_conflict_retry", "attempt", attempt+1, "endpoint", c.cfg.Endpoint)
				continue
			}
			if err != nil {
				dlog.Warn("sync_upload_failed", "attempt", attempt+1, "endpoint", c.cfg.Endpoint, "err", err)
				return SyncResult{}, err
			}
		}

		now := time.Now().UTC()
		_ = store.MarkWebDAVSynced(now)
		dlog.Info("sync_completed",
			"attempts", attempt+1,
			"remote_found", found,
			"uploaded", needUpload,
			"playlists", len(merged.Playlists),
			"favorites", len(merged.Favorites),
		)
		return SyncResult{
			Playlists:          len(merged.Playlists),
			Favorites:          len(merged.Favorites),
			History:            len(merged.History),
			TrackMetaOverrides: len(merged.TrackMetaOverrides),
			LyricOffsets:       len(merged.LyricOffsets),
			RemoteFound:        found,
			SyncedAt:           now,
		}, nil
	}
	dlog.Warn("sync_conflict_exhausted", "max_attempts", maxSyncAttempts, "endpoint", c.cfg.Endpoint)
	return SyncResult{}, errors.New("多端并发写入过于频繁，已自动中止以防覆盖，请稍后重试")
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
		Playlists:          len(payload.Playlists),
		Favorites:          len(payload.Favorites),
		History:            len(payload.History),
		TrackMetaOverrides: len(payload.TrackMetaOverrides),
		LyricOffsets:       len(payload.LyricOffsets),
		RemoteFound:        true,
		SyncedAt:           now,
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
		Playlists:          len(remote.Playlists),
		Favorites:          len(remote.Favorites),
		History:            len(remote.History),
		TrackMetaOverrides: len(remote.TrackMetaOverrides),
		LyricOffsets:       len(remote.LyricOffsets),
		RemoteFound:        true,
		SyncedAt:           now,
	}, nil
}
