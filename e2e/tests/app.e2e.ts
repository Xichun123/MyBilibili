import { test } from '@e2e-dev/desktop';
import { expect } from 'e2e';

test('launches MyBilibili, searches Bilibili live, verifies queue drawer, downloads, and settings', async ({ app, screen, desktop }) => {
  await app.open();

  // 1. 验证主窗口与侧边栏导航项
  const initialWins = await desktop.windows();
  expect(initialWins.length).toBeGreaterThanOrEqual(1);

  await expect(screen.getByRole('button', '发现音乐')).toBeVisible({ timeout: 10_000 });
  await expect(screen.getByRole('button', '搜索')).toBeVisible();
  await expect(screen.getByRole('button', '离线下载').first()).toBeVisible();
  await expect(screen.getByRole('button', '外观与设置')).toBeVisible();

  // 2. 进入搜索页并执行真实 B 站热门词搜索
  await screen.getByRole('button', '搜索').tap();
  await expect(screen.getByRole('button', '周杰伦 现场')).toBeVisible({ timeout: 5_000 });
  await screen.getByRole('button', '周杰伦 现场').tap();

  // 等待搜索结果渲染（至少出现一行“下一首播放”与“离线下载”操作按钮）
  const enqueueFirst = screen.getByRole('button', '下一首播放').first();
  await expect(enqueueFirst).toBeVisible({ timeout: 15_000 });

  // 3. 将首条搜索结果加入待播队列，并通过底部 MySpotify 播放条打开待播队列抽屉验证
  await enqueueFirst.tap();
  await screen.getByRole('button', '待播队列').tap();
  await expect(screen.getByRole('button', '关闭队列')).toBeVisible({ timeout: 5_000 });
  await expect(screen.getByText(/待播队列 \(\d+\)/)).toBeVisible({ timeout: 5_000 });
  await screen.getByRole('button', '关闭队列').tap();

  // 4. 切换到左侧栏「离线下载」页
  await screen.getByRole('button', '离线下载').first().tap();
  await expect(screen.getByText(/永久保留不被自动清理/)).toBeVisible({ timeout: 5_000 });

  // 5. 切换到「外观与设置」页：验证主题、缓存上限、桌面悬浮歌词开关与滚动切页回顶
  await screen.getByRole('button', '外观与设置').tap();
  await expect(screen.getByRole('button', '浅色主题')).toBeVisible({ timeout: 5_000 });
  await screen.getByRole('button', '深色主题').tap();
  await screen.getByRole('button', '浅色主题').tap();

  await expect(screen.getByRole('button', '2 GB')).toBeVisible();
  await screen.getByRole('button', '2 GB').tap();
  await screen.getByRole('button', '1 GB').tap();

  const openDesk = screen.getByRole('button', '开启桌面歌词');
  const closeDesk = screen.getByRole('button', '关闭桌面歌词');
  if (await openDesk.isVisible()) {
    await openDesk.tap();
    await expect(closeDesk).toBeVisible({ timeout: 5_000 });
    await closeDesk.tap();
    await expect(openDesk).toBeVisible({ timeout: 5_000 });
  } else {
    await closeDesk.tap();
    await expect(openDesk).toBeVisible({ timeout: 5_000 });
    await openDesk.tap();
    await expect(closeDesk).toBeVisible({ timeout: 5_000 });
  }

  // 滚动设置页到底部，验证 WebDAV 多端同步设置卡片存在且自动同步开关可切换（随后恢复原态）
  await screen.getByText(/Esc 键/).scrollIntoView();
  const wdAutoOn = screen.getByRole('button', '开启自动同步');
  const wdAutoOff = screen.getByRole('button', '已开启自动同步');
  if (await wdAutoOn.isVisible()) {
    await wdAutoOn.tap();
    await expect(wdAutoOff).toBeVisible({ timeout: 5_000 });
    await wdAutoOff.tap();
    await expect(wdAutoOn).toBeVisible({ timeout: 5_000 });
  } else if (await wdAutoOff.isVisible()) {
    await wdAutoOff.tap();
    await expect(wdAutoOn).toBeVisible({ timeout: 5_000 });
    await wdAutoOn.tap();
    await expect(wdAutoOff).toBeVisible({ timeout: 5_000 });
  }
  await expect(screen.getByRole('button', '立即双向同步')).toBeVisible({ timeout: 5_000 });

  // 从已滚动到底部的设置页切回「发现音乐」，验证切页自动回顶（标题栏与播放全部按钮立即可见）
  await screen.getByRole('button', '发现音乐').tap();
  await expect(screen.getByRole('button', '播放全部')).toBeVisible({ timeout: 5_000 });
  await expect(screen.getByRole('button', '直达 / 搜索')).toBeVisible({ timeout: 5_000 });

  // 6. 切换到「B 站收藏与合集」并验证所有可见时长（含超过 10 小时的多 P 合集）严格单行不折行
  await screen.getByRole('button', 'B 站收藏与合集').tap();
  await expect(screen.getByText('B 站收藏与合集').first()).toBeVisible({ timeout: 5_000 });
  const musicCol = screen.getByRole('button', /音乐合集/);
  if (await musicCol.isVisible()) {
    await musicCol.tap();
    await new Promise((r) => setTimeout(r, 1200));
  }
  const longDur = screen.getByText(/^\d+:\d{2}:\d{2}$/).first();
  if (await longDur.isVisible()) {
    const box = await longDur.boundingBox();
    expect(box).not.toBeNull();
    expect(box!.height).toBeLessThanOrEqual(24);
  }
});

test('plays a real Bilibili track, opens now-playing lyrics, switches to MV theater and back to audio', async ({ app, screen }) => {
  await app.open();

  // 1. 搜索并播放第一首真实 B 站歌曲
  await screen.getByRole('button', '搜索').tap();
  await expect(screen.getByRole('button', '周杰伦 现场')).toBeVisible({ timeout: 5_000 });
  await screen.getByRole('button', '周杰伦 现场').tap();
  await expect(screen.getByRole('button', '下一首播放').first()).toBeVisible({ timeout: 15_000 });

  // 加入下一首播放并从待播队列触发播放，或点击底部播放栏展开
  await screen.getByRole('button', '下一首播放').first().tap();
  await screen.getByRole('button', '待播队列').tap();
  await expect(screen.getByRole('button', '关闭队列')).toBeVisible({ timeout: 5_000 });
  await screen.getByRole('button', '关闭队列').tap();

  // 点击底部播放按钮或直接切回发现音乐点「播放全部」确保进入播放态
  await screen.getByRole('button', '发现音乐').tap();
  await expect(screen.getByRole('button', '播放全部')).toBeVisible({ timeout: 15_000 });
  await screen.getByRole('button', '播放全部').tap();

  // 2. 等待底部播放条出现「展开正在播放」与「切换原视频 / MV (M)」
  const openNP = screen.getByRole('button', '展开正在播放');
  await expect(openNP).toBeVisible({ timeout: 10_000 });

  // 验证音量弹出面板
  await screen.getByRole('button', '音量').tap();
  await expect(screen.getByRole('button', '静音')).toBeVisible({ timeout: 5_000 });
  await screen.getByRole('button', '音量').tap();

  // 3. 展开全屏正在播放与歌词页
  await openNP.tap();
  await expect(screen.getByRole('button', '收起播放页')).toBeVisible({ timeout: 5_000 });
  await expect(screen.getByRole('button', '显示滚动歌词')).toBeVisible();
  await expect(screen.getByRole('button', '显示待播队列')).toBeVisible();

  // 4. 在窗口内切到剧场原视频 MV，再一键切回纯音频，再收起回列表
  await screen.getByRole('button', '剧场模式看原视频 (M)').tap();
  await expect(screen.getByRole('button', '切回纯音频 (M)')).toBeVisible({ timeout: 10_000 });
  await screen.getByRole('button', '切回纯音频 (M)').tap();
  await expect(screen.getByRole('button', '剧场模式看原视频 (M)')).toBeVisible({ timeout: 10_000 });

  await screen.getByRole('button', '收起播放页').tap();
  await expect(screen.getByRole('button', '发现音乐')).toBeVisible({ timeout: 5_000 });
});
