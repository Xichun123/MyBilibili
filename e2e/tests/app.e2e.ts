import { test } from '@e2e-dev/desktop';
import { expect } from 'e2e';
import { execSync } from 'node:child_process';
import { copyFileSync, mkdirSync } from 'node:fs';
import { resolve } from 'node:path';

function hasActiveCJKIME(): boolean {
  try {
    const out = execSync(
      'defaults read ~/Library/Preferences/com.apple.HIToolbox.plist AppleSelectedInputSources',
      { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] },
    );
    return /Input Mode|pinyin|wetype|sogou|rime|SCIM|TCIM/i.test(out);
  } catch {
    return false;
  }
}

const auditDir = process.env.E2E_AUDIT_DIR ? resolve(process.env.E2E_AUDIT_DIR) : '';

async function snap(app: { screenshot: (label?: string) => Promise<string> }, name: string) {
  if (!auditDir) return;
  await new Promise((r) => setTimeout(r, 420));
  const path = await app.screenshot(name);
  mkdirSync(auditDir, { recursive: true });
  copyFileSync(path, resolve(auditDir, `${name}.png`));
}

test.describe('macOS Desktop', { platforms: ['macos'] }, () => {
test('launches MyBilibili, searches Bilibili live, verifies queue drawer, downloads, and settings', async ({ app, screen, desktop }) => {
  await app.open();

  // 1. 验证主窗口与侧边栏导航项
  const initialWins = await desktop.windows();
  expect(initialWins.length).toBeGreaterThanOrEqual(1);

  await expect(screen.getByRole('button', '发现音乐')).toBeVisible({ timeout: 10_000 });
  await expect(screen.getByRole('button', '搜索')).toBeVisible();
  await expect(screen.getByRole('button', '离线下载').first()).toBeVisible();
  await expect(screen.getByRole('button', '外观与设置')).toBeVisible();

  // 先统一切到深色主题，保证前半段深色巡检不受上次持久化浅色主题影响
  await screen.getByRole('button', '外观与设置').tap();
  await expect(screen.getByRole('button', '深色主题')).toBeVisible({ timeout: 5_000 });
  await screen.getByRole('button', '深色主题').tap();
  await screen.getByRole('button', '发现音乐').tap();
  await expect(screen.getByRole('button', '播放全部')).toBeVisible({ timeout: 10_000 });
  await snap(app, '01-discover-dark');

  // 1.5 切换到「歌单」板块，验证真实 B 站多 P 歌单加载、「学习」分类切换与点击展开多 P 详情页
  await screen.getByRole('button', '歌单').tap();
  await expect(screen.getByRole('button', '学习')).toBeVisible({ timeout: 5_000 });
  await expect(screen.getByRole('button', '连播整张歌单').first()).toBeVisible({ timeout: 15_000 });
  await snap(app, '01b-playlists-featured-dark');
  await screen.getByRole('button', '学习').tap();
  await expect(screen.getByRole('button', '连播整张歌单').first()).toBeVisible({ timeout: 15_000 });
  await snap(app, '01c-playlists-study-dark');
  // 切回热歌榜，确保后续流程发现页处于默认热歌单曲流
  await screen.getByRole('button', '热歌榜').tap();
  await expect(screen.getByRole('button', '播放全部')).toBeVisible({ timeout: 10_000 });

  // 2. 进入搜索页并逐字输入含 l/m/空格 的真实关键词，验证不与全局单键快捷键冲突
  await screen.getByRole('button', '搜索').tap();
  const searchBox = screen.getByRole('textbox', /搜歌名/);
  await expect(searchBox).toBeVisible({ timeout: 5_000 });
  await searchBox.tap();
  await searchBox.pressSequentially('love music l');
  if (!hasActiveCJKIME()) {
    await expect(searchBox).toHaveValue('love music l');
  } else {
    // 后台非抢焦点 E2E 下，若系统当前激活中文/拼音输入法，interpretKeyEvents 会截留小写字母；
    // 此时仍校验未触发全局 M/L 快捷键，完整快捷键隔离由 Go 无头单测覆盖。
    await expect(searchBox).toBeVisible();
    await expect(screen.getByRole('button', '切回纯音频 (M)')).toBeHidden();
  }
  await searchBox.fill('周杰伦 现场');
  await screen.getByRole('button', '搜索').last().tap();

  // 等待搜索结果渲染（至少出现一行“下一首播放”与“离线下载”操作按钮）
  const enqueueFirst = screen.getByRole('button', '下一首播放').first();
  await expect(enqueueFirst).toBeVisible({ timeout: 15_000 });
  await snap(app, '02-search-results');

  // 3. 将首条搜索结果加入待播队列，并通过底部 MySpotify 播放条打开待播队列抽屉验证
  await enqueueFirst.tap();
  await screen.getByRole('button', '待播队列').tap();
  await expect(screen.getByRole('button', '关闭队列')).toBeVisible({ timeout: 5_000 });
  await expect(screen.getByText(/待播队列 \(\d+\)/)).toBeVisible({ timeout: 5_000 });
  await snap(app, '03-queue-drawer');
  await screen.getByRole('button', '关闭队列').tap();

  // 3.5 搜索页切到「歌单」单独搜索指定歌手多 P 歌单，验证真实 B 站歌单卡片渲染并可切回「单曲」
  await searchBox.fill('王力宏');
  await screen.getByRole('button', '歌单').tap();
  await expect(screen.getByRole('button', '连播整张歌单').first()).toBeVisible({ timeout: 20_000 });
  await snap(app, '02b-search-playlists-dark');
  await screen.getByRole('button', '单曲').tap();
  await expect(screen.getByRole('button', '下一首播放').first()).toBeVisible({ timeout: 15_000 });

  // 3.6 搜索长视频合集关键词，验证搜索结果自动补齐并展示“展开视频分 P”按钮，点击可展开分 P 详情并返回
  await searchBox.fill('华语经典 无损');
  await screen.getByRole('button', '搜索').last().tap();
  const expandBtn = screen.getByRole('button', '展开视频分 P').first();
  await expect(expandBtn).toBeVisible({ timeout: 15_000 });
  await expandBtn.tap();
  await expect(screen.getByRole('button', '← 返回')).toBeVisible({ timeout: 10_000 });
  await screen.getByRole('button', '← 返回').tap();
  await expect(screen.getByRole('button', '下一首播放').first()).toBeVisible({ timeout: 5_000 });

  // 4. 切换到左侧栏「离线下载」页
  await screen.getByRole('button', '离线下载').first().tap();
  await expect(screen.getByText(/永久保留不被自动清理/)).toBeVisible({ timeout: 5_000 });

  // 4.5 切换到「导入外部歌单」页并验证纯文本解析、实时 B 站匹配、换源弹窗与返回（不污染真实曲库）
  await screen.getByRole('button', '导入歌单').tap();
  await expect(screen.getByText('导入外部歌单')).toBeVisible({ timeout: 5_000 });
  const importBox = screen.getByRole('textbox', '歌单链接或曲目文本');
  await expect(importBox).toBeVisible({ timeout: 5_000 });
  await importBox.fill('晴天 - 周杰伦');
  await screen.getByRole('button', '解析并匹配 B 站曲目').tap();
  const swapBtn = screen.getByRole('button', /换源 晴天/);
  await expect(swapBtn).toBeVisible({ timeout: 20_000 });
  await snap(app, '03b-import-playlist-dark');
  await swapBtn.tap();
  await expect(screen.getByText(/更换匹配视频/)).toBeVisible({ timeout: 5_000 });
  await snap(app, '03c-import-swap-dark');
  await screen.getByRole('button', '关闭').tap();
  await expect(screen.getByText(/更换匹配视频/)).toBeHidden({ timeout: 5_000 });
  await screen.getByRole('button', '← 返回').tap();

  // 5. 切换到「外观与设置」页：验证主题、缓存上限、桌面悬浮歌词开关与滚动切页回顶
  await screen.getByRole('button', '外观与设置').tap();
  await expect(screen.getByRole('button', '浅色主题')).toBeVisible({ timeout: 5_000 });
  await screen.getByRole('button', '深色主题').tap();
  await snap(app, '04-settings-top-dark');
  await screen.getByRole('button', '浅色主题').tap();
  await snap(app, '05-settings-top-light');

  // 验证「播放与音质」偏好设置与 MV 叠加歌词、桌面悬浮歌词开关（切换后恢复原态）
  await expect(screen.getByRole('button', '自动最高')).toBeVisible({ timeout: 5_000 });
  await screen.getByRole('button', '132K 标准').tap();
  await screen.getByRole('button', '自动最高').tap();

  const mvSwitch = screen.getByRole('button', '原视频（MV）叠加歌词');
  await expect(mvSwitch).toBeVisible({ timeout: 5_000 });
  await mvSwitch.tap();
  await mvSwitch.tap();

  // 验证「收藏单曲防重模式」与「自动精简 B 站视频标题」开关可切换并恢复
  await screen.getByText('收藏单曲防重模式').first().scrollIntoView();
  const dedupSwitch = screen.getByRole('button', '收藏单曲防重模式');
  await expect(dedupSwitch).toBeVisible({ timeout: 5_000 });
  await dedupSwitch.tap();
  await dedupSwitch.tap();

  await screen.getByText('自动精简 B 站视频标题').first().scrollIntoView();
  const smartTitleSwitch = screen.getByRole('button', '自动精简 B 站视频标题');
  await expect(smartTitleSwitch).toBeVisible({ timeout: 5_000 });
  await smartTitleSwitch.tap();
  await smartTitleSwitch.tap();

  await screen.getByText('开启桌面悬浮歌词').scrollIntoView();
  const deskSwitch = screen.getByRole('button', '桌面悬浮歌词').first();
  await expect(deskSwitch).toBeVisible({ timeout: 5_000 });
  await deskSwitch.tap();
  await deskSwitch.tap();

  // 滚动设置页验证可视化缓存上限、WebDAV 自动同步、美化后的 GitHub 开源仓库卡片与键帽快捷键卡片（随后恢复原态）
  await screen.getByText('临时缓存上限').scrollIntoView();
  await expect(screen.getByRole('button', '2 GB')).toBeVisible({ timeout: 5_000 });
  await screen.getByRole('button', '2 GB').tap();
  await screen.getByRole('button', '1 GB').tap();

  await screen.getByText('立即双向同步').scrollIntoView();
  const wdSwitch = screen.getByRole('button', 'WebDAV 自动同步');
  await expect(wdSwitch).toBeVisible({ timeout: 5_000 });
  await wdSwitch.tap();
  await wdSwitch.tap();
  await expect(screen.getByRole('button', '立即双向同步')).toBeVisible({ timeout: 5_000 });

  await screen.getByText('Esc').scrollIntoView();
  await snap(app, '06-settings-bottom-light');
  await expect(screen.getByRole('button', 'GitHub 开源仓库')).toBeVisible({ timeout: 5_000 });
  await expect(screen.getByRole('button', '打开 GitHub')).toBeVisible({ timeout: 5_000 });
  await expect(screen.getByRole('button', '复制 GitHub 地址')).toBeVisible({ timeout: 5_000 });

  // 从已滚动到底部的设置页切回「发现音乐」，验证切页自动回顶（标题栏与播放全部按钮立即可见）
  await screen.getByRole('button', '发现音乐').tap();
  await expect(screen.getByRole('button', '播放全部')).toBeVisible({ timeout: 5_000 });
  await expect(screen.getByRole('button', '直达 / 搜索')).toBeVisible({ timeout: 5_000 });
  await snap(app, '07-discover-light');

  // 浅色主题下再核对一次歌单推荐页（含「学习」分类已缓存秒开）
  await screen.getByRole('button', '歌单').tap();
  await expect(screen.getByRole('button', '连播整张歌单').first()).toBeVisible({ timeout: 10_000 });
  await snap(app, '07b-playlists-light');
  await screen.getByRole('button', '热歌榜').tap();

  // 6. 切换到「B 站收藏与合集」并验证所有可见时长（含超过 10 小时的多 P 合集）严格单行不折行
  await screen.getByRole('button', 'B 站收藏与合集').tap();
  await expect(screen.getByText('B 站收藏与合集').first()).toBeVisible({ timeout: 5_000 });
  await snap(app, '08-bili-folders-light');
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

  // 1. 搜索并播放第一首真实 B 站歌曲（命中本地搜索历史胶囊或直接输入）
  await screen.getByRole('button', '搜索').tap();
  const histChip = screen.getByRole('button', '周杰伦 现场');
  if (await histChip.isVisible()) {
    await histChip.tap();
  } else {
    const searchBox = screen.getByRole('textbox', /搜歌名/);
    await expect(searchBox).toBeVisible({ timeout: 5_000 });
    await searchBox.fill('周杰伦 现场');
    await screen.getByRole('button', '搜索').last().tap();
  }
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

  // 验证底部播放条单按钮播放模式下拉选择器（一步直选随机播放再切回列表循环）
  const barLoop = screen.getByRole('button', /播放模式：/);
  await expect(barLoop).toBeVisible({ timeout: 5_000 });
  await barLoop.tap();
  await expect(screen.getByRole('button', '单曲循环')).toBeVisible({ timeout: 5_000 });
  await expect(screen.getByRole('button', '随机播放')).toBeVisible({ timeout: 5_000 });
  await screen.getByRole('button', '随机播放').tap();
  await expect(screen.getByRole('button', '播放模式：随机播放')).toBeVisible({ timeout: 5_000 });
  await screen.getByRole('button', '播放模式：随机播放').tap();
  await screen.getByRole('button', '列表循环').tap();
  await expect(screen.getByRole('button', '播放模式：列表循环')).toBeVisible({ timeout: 5_000 });

  // 验证音量弹出面板
  await screen.getByRole('button', '音量').tap();
  await expect(screen.getByRole('button', '静音')).toBeVisible({ timeout: 5_000 });
  await screen.getByRole('button', '音量').tap();

  // 验证底部播放条音质标可点击展开音质切换菜单并可实际切换
  const barQual = screen.getByRole('button', '切换音质');
  await expect(barQual).toBeVisible({ timeout: 10_000 });
  await barQual.tap();
  await expect(screen.getByText(/默认：/)).toBeVisible({ timeout: 5_000 });
  await barQual.tap();
  await expect(screen.getByText(/默认：/)).toBeHidden({ timeout: 5_000 });

  // 3. 展开全屏正在播放与歌词页，验证编辑歌名/查看原视频弹窗与左上角音质标下拉切换菜单
  await openNP.tap();
  await expect(screen.getByRole('button', '收起播放页')).toBeVisible({ timeout: 5_000 });
  await expect(screen.getByRole('button', '显示滚动歌词')).toBeVisible();
  await expect(screen.getByRole('button', '显示待播队列')).toBeVisible();
  await snap(app, '09-now-playing');

  await screen.getByRole('button', '编辑歌名与歌手').tap();
  await expect(screen.getByText('B 站原视频标题')).toBeVisible({ timeout: 5_000 });
  await snap(app, '09b-edit-track-meta');
  await screen.getByRole('button', '取消').tap();
  await expect(screen.getByText('B 站原视频标题')).toBeHidden({ timeout: 5_000 });

  const npQual = screen.getByRole('button', '切换音质');
  await expect(npQual).toBeVisible({ timeout: 5_000 });
  await npQual.tap();
  await expect(screen.getByText(/默认：/)).toBeVisible({ timeout: 5_000 });
  const opt64 = screen.getByRole('button', '64K 流畅');
  if (await opt64.isVisible()) {
    await opt64.tap();
    await new Promise((r) => setTimeout(r, 800));
    await npQual.tap();
    const opt192 = screen.getByRole('button', '192K 高品质');
    if (await opt192.isVisible()) {
      await opt192.tap();
    } else {
      await npQual.tap();
    }
  } else {
    await npQual.tap();
  }
  await expect(screen.getByText(/默认：/)).toBeHidden({ timeout: 5_000 });

  // 4. 在窗口内切到剧场原视频 MV，验证加载暗幕真正退去、叠加歌词默认关闭、点击右上角「歌词」可开关，再一键切回纯音频
  await screen.getByRole('button', '剧场模式看原视频 (M)').tap();
  await expect(screen.getByRole('button', '切回纯音频 (M)')).toBeVisible({ timeout: 10_000 });
  await expect(screen.getByText('正在加载原视频画面…')).toBeHidden({ timeout: 15_000 });
  const mvLrcToggle = screen.getByRole('button', '显示 / 隐藏 MV 叠加歌词 (L)');
  await expect(mvLrcToggle).toBeVisible({ timeout: 5_000 });
  // 默认隐藏状态下，歌词时间微调按钮不出现；点开后出现，再点关恢复隐藏
  expect(await screen.getByRole('button', '歌词提前 0.5 秒').isVisible()).toBe(false);
  await mvLrcToggle.tap();
  await expect(screen.getByRole('button', '歌词提前 0.5 秒')).toBeVisible({ timeout: 5_000 });
  await mvLrcToggle.tap();
  await expect(screen.getByRole('button', '歌词提前 0.5 秒')).toBeHidden({ timeout: 5_000 });

  await screen.getByRole('button', '切回纯音频 (M)').tap();
  await expect(screen.getByRole('button', '剧场模式看原视频 (M)')).toBeVisible({ timeout: 10_000 });

  await screen.getByRole('button', '收起播放页').tap();
  await expect(screen.getByRole('button', '发现音乐')).toBeVisible({ timeout: 5_000 });

  // 5. 验证「一起听」真实建房、模式切换与退房流程（直连 comusic.ixichun.com）
  await screen.getByRole('button', '一起听歌').tap();
  await expect(screen.getByRole('button', '创建并开始一起听')).toBeVisible({ timeout: 5_000 });
  await expect(screen.getByRole('button', '粘贴并加入')).toBeVisible({ timeout: 5_000 });
  await expect(screen.getByRole('button', '修改昵称')).toBeVisible({ timeout: 5_000 });
  await snap(app, '10-room-lobby-dark');
  await screen.getByRole('button', '创建并开始一起听').tap();
  await expect(screen.getByRole('button', '复制邀请口令')).toBeVisible({ timeout: 10_000 });
  await expect(screen.getByText(/在线成员 \(1\//)).toBeVisible({ timeout: 5_000 });
  await snap(app, '11-room-active-dark');
  await screen.getByRole('button', '退出房间').tap();
  await expect(screen.getByRole('button', '创建并开始一起听')).toBeVisible({ timeout: 5_000 });
  await screen.getByRole('button', '关闭').tap();
});
});
