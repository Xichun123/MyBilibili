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

    // 1. 发现页（深色主题）
    await expect(screen.getByText('发现音乐').first()).toBeVisible({ timeout: 15_000 });
    await snap(app, '01-discover-dark');

    // 2. 搜索页（空态 + 输入关键词搜索 + 结果页与本地搜索历史）
    await screen.getByText('搜索').last().tap();
    const searchInput = screen.getByRole('textbox').first();
    await expect(searchInput).toBeVisible({ timeout: 8_000 });
    await snap(app, '02-search-empty');

    await searchInput.pressSequentially('周杰伦 现场');
    await screen.getByRole('button', '搜索').first().tap();
    await expect(screen.getByRole('button', '离线下载').first()).toBeVisible({ timeout: 15_000 });
    await snap(app, '03-search-results');

    // 3. 音乐库各单行横向胶囊子标签
    await screen.getByText('曲库').last().tap();
    await expect(screen.getByRole('button', '我喜欢')).toBeVisible({ timeout: 8_000 });
    await snap(app, '04-library-fav');

    await screen.getByRole('button', 'B站收藏').tap();
    await expect(screen.getByRole('button', '立即登录')).toBeVisible({ timeout: 5_000 });
    await snap(app, '05-library-bili');

    await screen.getByRole('button', '歌单').tap();
    await expect(screen.getByRole('button', '新建歌单').first()).toBeVisible({ timeout: 5_000 });
    await snap(app, '06-library-playlists');

    await screen.getByRole('button', '离线').tap();
    await snap(app, '07-library-offline');

    // 4. 设置页一级清爽概览（深色）
    await screen.getByText('设置').last().tap();
    await expect(screen.getByRole('button', '外观主题')).toBeVisible({ timeout: 8_000 });
    await snap(app, '08-settings-dark');

    // 登录底部抽屉（扫码 + 粘贴 Cookie 无状态串味）
    await screen.getByText('曲库').last().tap();
    await screen.getByRole('button', 'B站收藏').tap();
    await screen.getByRole('button', '立即登录').tap();
    await expect(screen.getByRole('button', '粘贴 Cookie')).toBeVisible({ timeout: 5_000 });
    await snap(app, '09-login-sheet-qr');

    await screen.getByRole('button', '粘贴 Cookie').tap();
    await expect(screen.getByRole('button', '验证并登录')).toBeVisible({ timeout: 5_000 });
    await snap(app, '10-login-sheet-cookie');
    await device.back();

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

    // 浅色主题下打开 Vaul 登录抽屉，复核纯黑景深底与顶部状态栏无缝衔接
    await screen.getByText('曲库').last().tap();
    await expect(screen.getByRole('button', '立即登录')).toBeVisible({ timeout: 5_000 });
    await screen.getByRole('button', '立即登录').tap();
    await expect(screen.getByRole('button', '粘贴 Cookie')).toBeVisible({ timeout: 5_000 });
    await snap(app, '12b-login-sheet-light');
    await device.back();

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

    await screen.getByRole('button', '收起播放页').tap();
    await expect(screen.getByRole('button', '播放全部')).toBeVisible({ timeout: 8_000 });
  });
});
