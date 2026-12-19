import { expect } from 'e2e';
import { test as base } from '@e2e-dev/mobile';
import { copyFileSync, mkdirSync } from 'node:fs';
import { resolve } from 'node:path';

const auditDir = process.env.E2E_AUDIT_DIR ? resolve(process.env.E2E_AUDIT_DIR) : '';

const test = base.extend<{}, { installed: void }>({
  installed: [
    async ({ device }, use) => {
      if (process.env.E2E_INSTALL_APK === '1') {
        await device.installApp();
      }
      await use();
    },
    { scope: 'worker', auto: true },
  ],
});

async function snap(app: { screenshot: (label?: string) => Promise<string> }, name: string) {
  await new Promise((r) => setTimeout(r, 420));
  const path = await app.screenshot(name);
  if (auditDir) {
    mkdirSync(auditDir, { recursive: true });
    copyFileSync(path, resolve(auditDir, `${name}.png`));
  }
}

test.describe('Android Mobile', { platforms: ['android'] }, () => {
  test('walks core tabs, search, library, settings, login sheet, playback, queue and MV', async ({ app, device, screen }) => {
    await app.open();

    // 先确保从深色主题起步，避免上一轮持久化主题状态干扰深/浅双主题对照巡检
    await expect(screen.getByText('设置').last()).toBeVisible({ timeout: 15_000 });
    await screen.getByText('设置').last().tap();
    await expect(screen.getByRole('button', '外观主题')).toBeVisible({ timeout: 8_000 });
    await screen.getByRole('button', '外观主题').tap();
    await expect(screen.getByRole('button', '深色主题')).toBeVisible({ timeout: 8_000 });
    await screen.getByRole('button', '深色主题').tap();
    await screen.getByText('发现').last().tap();

    // 1. 发现页（深色主题）+ 多 P 歌单推荐板块真机验证
    await expect(screen.getByText('发现音乐').first()).toBeVisible({ timeout: 15_000 });
    await snap(app, '01-discover-dark');

    await screen.getByRole('button', '歌单').tap();
    await expect(screen.getByRole('button', '学习')).toBeVisible({ timeout: 5_000 });
    await expect(screen.getByText('正在筛选多 P 歌单')).toBeHidden({ timeout: 20_000 });
    await expect(screen.getByRole('button', /合集|歌单|精选|神仙|分[pP]/).first()).toBeVisible({ timeout: 10_000 });
    await snap(app, '01b-discover-playlists-dark');
    await screen.getByRole('button', '学习').tap();
    await expect(screen.getByText('正在筛选多 P 歌单')).toBeHidden({ timeout: 20_000 });
    await snap(app, '01c-discover-playlists-study-dark');
    await screen.getByRole('button', '热歌').tap();
    await expect(screen.getByRole('button', '播放全部')).toBeVisible({ timeout: 15_000 });

    // 2. 搜索页（空态 + 单曲搜索 + 独立「歌单」模式多 P 歌单搜索 + 切回单曲）
    await screen.getByText('搜索').last().tap();
    const searchInput = screen.getByRole('textbox').first();
    await expect(searchInput).toBeVisible({ timeout: 8_000 });
    await snap(app, '02-search-empty');

    await searchInput.pressSequentially('Beyond');
    await screen.getByRole('button', '搜索').first().tap();
    await expect(screen.getByRole('button', '离线下载').first()).toBeVisible({ timeout: 15_000 });
    await snap(app, '03-search-results');

    await screen.getByRole('button', '歌单').tap();
    await expect(screen.getByText(/歌单结果 · \d+ 个/)).toBeVisible({ timeout: 25_000 });
    await expect(screen.getByRole('button', /Beyond/i).first()).toBeVisible({ timeout: 10_000 });
    await snap(app, '03b-search-playlists-dark');
    await screen.scrollTo('bottom');
    const loadMorePlaylists = screen.getByRole('button', '加载更多歌单');
    if (await loadMorePlaylists.isVisible()) {
      await loadMorePlaylists.tap();
      await expect(screen.getByText('正在筛选更多歌单…')).toBeHidden({ timeout: 25_000 });
      await screen.scrollTo('bottom');
      await snap(app, '03c-search-playlists-more-dark');
    }
    await screen.scrollTo('top');
    await screen.getByRole('button', '单曲').tap();
    await expect(screen.getByRole('button', '离线下载').first()).toBeVisible({ timeout: 10_000 });

    // 3. 音乐库各单行横向胶囊子标签
    await screen.getByText('曲库').last().tap();
    await expect(screen.getByRole('button', '我喜欢')).toBeVisible({ timeout: 8_000 });
    await snap(app, '04-library-fav');

    await screen.getByRole('button', 'B站收藏').tap();
    await snap(app, '05-library-bili');
    const needLogin = await screen.getByRole('button', '立即登录').isVisible();

    await screen.getByRole('button', '歌单').tap();
    await expect(screen.getByRole('button', '新建歌单').first()).toBeVisible({ timeout: 5_000 });
    await expect(screen.getByRole('button', '导入歌单').first()).toBeVisible({ timeout: 5_000 });
    await snap(app, '06-library-playlists');

    await screen.getByRole('button', '导入歌单').first().tap();
    await expect(screen.getByText('导入外部歌单')).toBeVisible({ timeout: 5_000 });
    const mobImportBox = screen.getByRole('textbox').first();
    await expect(mobImportBox).toBeVisible({ timeout: 5_000 });
    await snap(app, '06b-import-playlist-empty-mobile');
    await mobImportBox.pressSequentially('Faded - Alan Walker');
    await screen.getByRole('button', '解析并匹配').tap();
    const mobSwapBtn = screen.getByRole('button', '换源').first();
    await expect(mobSwapBtn).toBeVisible({ timeout: 25_000 });
    await snap(app, '06c-import-playlist-matched-mobile');
    await mobSwapBtn.tap();
    await expect(screen.getByText(/换源 ·/)).toBeVisible({ timeout: 5_000 });
    await snap(app, '06d-import-swap-sheet-mobile');
    await screen.getByRole('button', '关闭').tap();
    await expect(screen.getByText(/换源 ·/)).toBeHidden({ timeout: 5_000 });
    await screen.getByRole('button', '← 返回').tap();

    await screen.getByRole('button', '离线').tap();
    await snap(app, '07-library-offline');

    // 4. 设置页一级清爽概览（深色）+ 二级子页验证防重开关与美化后的 GitHub 开源仓库卡片
    await screen.getByText('设置').last().tap();
    await expect(screen.getByRole('button', '外观主题')).toBeVisible({ timeout: 8_000 });
    await snap(app, '08-settings-dark');

    await screen.getByRole('button', '播放与音质').tap();
    const mobDedup = screen.getByRole('switch', '收藏单曲防重模式');
    await expect(mobDedup).toBeVisible({ timeout: 5_000 });
    await mobDedup.tap();
    await snap(app, '08b-playback-dedup');
    await mobDedup.tap();

    await screen.scrollTo('bottom');
    const mobSmartTitle = screen.getByRole('switch', '自动精简 B 站视频标题');
    await expect(mobSmartTitle).toBeVisible({ timeout: 5_000 });
    await mobSmartTitle.tap();
    await snap(app, '08b2-playback-smart-title');
    await mobSmartTitle.tap();
    await screen.getByRole('button', '返回设置').tap();

    await screen.getByRole('button', '软件更新').tap();
    await expect(screen.getByRole('button', 'GitHub 地址')).toBeVisible({ timeout: 8_000 });
    await snap(app, '08c-update-github');
    await screen.getByRole('button', '返回设置').tap();

    // 未登录态验证登录底部抽屉（扫码 + 粘贴 Cookie 无状态串味）
    if (needLogin) {
      await screen.getByText('曲库').last().tap();
      await screen.getByRole('button', 'B站收藏').tap();
      await screen.getByRole('button', '立即登录').tap();
      await expect(screen.getByRole('button', '粘贴 Cookie')).toBeVisible({ timeout: 5_000 });
      await snap(app, '09-login-sheet-qr');

      await screen.getByRole('button', '粘贴 Cookie').tap();
      await expect(screen.getByRole('button', '验证并登录')).toBeVisible({ timeout: 5_000 });
      await snap(app, '10-login-sheet-cookie');
      await device.back();
    }

    // 浅色主题巡检（进入二级「外观主题」切换浅色，再返回复核设置一级概览与浅色状态栏）
    await screen.getByText('设置').last().tap();
    await screen.getByRole('button', '外观主题').tap();
    await expect(screen.getByRole('button', '浅色主题')).toBeVisible({ timeout: 5_000 });
    await screen.getByRole('button', '浅色主题').tap();
    await device.back();
    await snap(app, '11-settings-light');

    await screen.getByText('发现').last().tap();
    await expect(screen.getByText('发现音乐').first()).toBeVisible({ timeout: 8_000 });
    await snap(app, '12-discover-light');

    // 浅色主题下打开 Vaul 登录抽屉（仅未登录态）
    if (needLogin) {
      await screen.getByText('曲库').last().tap();
      await expect(screen.getByRole('button', '立即登录')).toBeVisible({ timeout: 5_000 });
      await screen.getByRole('button', '立即登录').tap();
      await expect(screen.getByRole('button', '粘贴 Cookie')).toBeVisible({ timeout: 5_000 });
      await snap(app, '12b-login-sheet-light');
      await device.back();
    }

    // 切回深色主题
    await screen.getByText('设置').last().tap();
    await screen.getByRole('button', '外观主题').tap();
    await screen.getByRole('button', '深色主题').tap();
    await screen.getByText('发现').last().tap();

    // 5. 触发真实播放 -> 悬浮圆角迷你播放条 -> 全屏播放页 -> 队列抽屉 -> 原视频 MV
    await expect(screen.getByRole('button', '播放全部')).toBeVisible({ timeout: 15_000 });
    await screen.getByRole('button', '播放全部').tap();
    const openNP = screen.getByRole('button', '展开正在播放');
    await expect(openNP).toBeVisible({ timeout: 15_000 });
    await snap(app, '13-miniplayer');

    await openNP.tap();
    await expect(screen.getByRole('button', '收起播放页')).toBeVisible({ timeout: 8_000 });
    await snap(app, '14-nowplaying-cover');

    // 验证移动端全屏播放页「编辑歌名与歌手」抽屉可展示完整 B 站原视频标题并正常关闭
    await screen.getByRole('button', '编辑歌名与歌手').tap();
    await expect(screen.getByText('B 站原视频标题')).toBeVisible({ timeout: 5_000 });
    await snap(app, '14a-edit-track-meta-sheet');
    await screen.getByRole('button', '关闭').tap();
    await expect(screen.getByText('B 站原视频标题')).toBeHidden({ timeout: 5_000 });

    // 验证移动端单按钮播放模式底部选择抽屉（直接切换随机播放再切回列表循环）
    await screen.getByRole('button', /播放模式：/).tap();
    await expect(screen.getByText('选择播放模式')).toBeVisible({ timeout: 5_000 });
    await snap(app, '14b-loop-mode-sheet');
    await screen.getByRole('button', '随机播放').tap();
    await expect(screen.getByRole('button', '播放模式：随机播放')).toBeVisible({ timeout: 5_000 });
    await screen.getByRole('button', '播放模式：随机播放').tap();
    await screen.getByRole('button', '列表循环').tap();
    await expect(screen.getByRole('button', '播放模式：列表循环')).toBeVisible({ timeout: 5_000 });

    // 打开原生待播队列底部抽屉，并断言队列曲目列表已真实展开（防 0 高度塌缩回归）
    await screen.getByRole('button', '待播队列').tap();
    await expect(screen.getByRole('button', '关闭队列')).toBeVisible({ timeout: 5_000 });
    await expect(screen.getByRole('button', '移除').first()).toBeVisible({ timeout: 5_000 });
    await snap(app, '15-queue-sheet');
    await screen.getByRole('button', '关闭队列').tap();

    // 通过顶栏「歌曲 | MV」胶囊切换到原视频 MV，先确认 MV 舞台已挂载，再验证同步遮罩真正撤去（防 Android 端回归卡死）
    const mvBtn = screen.getByRole('button', '切换原视频画面');
    await expect(mvBtn).toBeVisible({ timeout: 5_000 });
    await mvBtn.tap();
    const fsBtn = screen.getByRole('button', '横屏全屏看原视频');
    await expect(fsBtn).toBeVisible({ timeout: 8_000 });
    await expect(screen.getByText('正在同步原视频画面…')).toBeHidden({ timeout: 20_000 });
    await snap(app, '16-nowplaying-mv');

    // 切入横屏全屏原视频，验证加载暗幕已撤去并可退出全屏回到竖屏
    await fsBtn.tap();
    await expect(screen.getByRole('button', '退出全屏')).toBeVisible({ timeout: 8_000 });
    await expect(screen.getByText('正在加载原视频画面…')).toBeHidden({ timeout: 15_000 });
    await snap(app, '16b-nowplaying-mv-fullscreen');
    await screen.getByRole('button', '退出全屏').tap();
    await expect(screen.getByRole('button', '切回纯音频')).toBeVisible({ timeout: 8_000 });

    // 切回歌曲封面，验证歌词视图与评论抽屉可用，再收起播放页
    await screen.getByRole('button', '切回纯音频').tap();
    await screen.getByRole('button', '切换歌词').tap();
    await expect(screen.getByRole('button', '手搜歌词')).toBeVisible({ timeout: 5_000 });
    await snap(app, '17-nowplaying-lyrics');
    await screen.getByRole('button', '切换歌词').tap();

    await screen.getByRole('button', '查看评论').tap();
    await expect(screen.getByRole('button', '关闭评论')).toBeVisible({ timeout: 8_000 });
    await snap(app, '18-comments-sheet');
    await screen.getByRole('button', '关闭评论').tap();

    // 验证移动端真机「一起听」直连 comusic.ixichun.com 建房、活跃面板与退房
    await screen.getByRole('button', '一起听歌').tap();
    await expect(screen.getByRole('button', '创建并开始一起听')).toBeVisible({ timeout: 8_000 });
    await expect(screen.getByRole('button', '粘贴并加入')).toBeVisible({ timeout: 5_000 });
    await expect(screen.getByRole('button', '修改昵称')).toBeVisible({ timeout: 5_000 });
    await snap(app, '19-room-lobby-mobile');
    await screen.getByRole('button', '创建并开始一起听').tap();
    await expect(screen.getByRole('button', '复制邀请口令')).toBeVisible({ timeout: 12_000 });
    await snap(app, '20-room-active-mobile');
    await screen.getByRole('button', '退出房间').tap();
    await expect(screen.getByRole('button', '创建并开始一起听')).toBeVisible({ timeout: 8_000 });
    await screen.getByRole('button', '关闭').tap();

    await screen.getByRole('button', '收起播放页').tap();
    await expect(screen.getByRole('button', '播放全部')).toBeVisible({ timeout: 8_000 });
    await expect(screen.getByRole('button', '打开一起听')).toBeVisible({ timeout: 5_000 });

    // 6. 验证首页（发现）二次返回防误触确认：首次返回停留首页并提示“再按一次返回退出到桌面”，2 秒内再按一次退出到桌面，重新打开正常恢复
    await device.back();
    await expect(screen.getByText('再按一次返回退出到桌面')).toBeVisible({ timeout: 1_500 });
    await expect(screen.getByRole('button', '播放全部')).toBeVisible({ timeout: 1_000 });
    await device.back();
    await expect(screen.getByRole('button', '播放全部')).toBeHidden({ timeout: 8_000 });
    await app.open();
    await expect(screen.getByRole('button', '播放全部')).toBeVisible({ timeout: 10_000 });
  });
});
