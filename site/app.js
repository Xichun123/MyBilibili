(function () {
  "use strict";

  var RELEASE_API = "/api/latest.json";
  var GITHUB_RELEASES = "https://github.com/Xichun123/MyBilibili/releases/latest";
  var CODE_ALPHABET = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ";
  var CODE_LABELED_RE = /(?:房间号|room|code)\s*[:：#]?\s*([2-9A-HJ-NP-Z]{6})\b/i;
  var CODE_TOKEN_RE = /\b([2-9A-HJ-NP-Z]{6})\b/i;

  function isValidRoomCode(code) {
    if (!code || code.length !== 6) return false;
    for (var i = 0; i < code.length; i++) {
      if (CODE_ALPHABET.indexOf(code.charAt(i)) === -1) return false;
    }
    return true;
  }

  function parseRoomCode(raw) {
    var s = (raw || "").trim();
    if (!s) return "";
    var compact = s.replace(/[\s-]+/g, "").toUpperCase();
    if (isValidRoomCode(compact)) return compact;
    var m = s.match(CODE_LABELED_RE);
    if (m && isValidRoomCode(m[1].toUpperCase())) return m[1].toUpperCase();
    var m2 = s.match(CODE_TOKEN_RE);
    if (m2 && isValidRoomCode(m2[1].toUpperCase())) return m2[1].toUpperCase();
    return "";
  }

  function formatSize(bytes) {
    if (!bytes || bytes <= 0) return "";
    var mb = bytes / (1024 * 1024);
    if (mb >= 10) return mb.toFixed(1) + " MB";
    return mb.toFixed(2) + " MB";
  }

  function formatDate(iso) {
    if (!iso) return "";
    var d = new Date(iso);
    if (isNaN(d.getTime())) return "";
    var y = d.getFullYear();
    var m = String(d.getMonth() + 1).padStart(2, "0");
    var day = String(d.getDate()).padStart(2, "0");
    return "发布于 " + y + "-" + m + "-" + day;
  }

  function detectClientOS() {
    var ua = (navigator.userAgent || "").toLowerCase();
    var plat = (navigator.platform || "").toLowerCase();
    if (ua.indexOf("android") !== -1) {
      return { os: "android", arch: "arm64", label: "Android" };
    }
    if (ua.indexOf("windows") !== -1 || plat.indexOf("win") !== -1) {
      var winArm = ua.indexOf("arm64") !== -1 || ua.indexOf("aarch64") !== -1;
      return { os: "windows", arch: winArm ? "arm64" : "amd64", label: "Windows" };
    }
    if (ua.indexOf("mac") !== -1 || plat.indexOf("mac") !== -1) {
      // macOS 浏览器多数隐藏 Apple Silicon，优先默认推荐 arm64，列表同时展示 Intel
      return { os: "macos", arch: "arm64", label: "macOS" };
    }
    if (ua.indexOf("linux") !== -1 || plat.indexOf("linux") !== -1) {
      var linArm = ua.indexOf("arm64") !== -1 || ua.indexOf("aarch64") !== -1;
      return { os: "linux", arch: linArm ? "arm64" : "amd64", label: "Linux" };
    }
    return { os: "macos", arch: "arm64", label: "macOS" };
  }

  function classifyAssets(assets) {
    var groups = { macos: [], windows: [], linux: [], android: [] };
    if (!Array.isArray(assets)) return groups;

    assets.forEach(function (a) {
      var name = (a && a.name) || "";
      var url = (a && a.browser_download_url) || "";
      if (!name || !url) return;
      if (name.endsWith(".delta") || name.endsWith(".json")) return;

      var lower = name.toLowerCase();
      var item = {
        name: name,
        url: url,
        size: a.size || 0,
        title: name,
        desc: "",
        priority: 99,
        recommended: false
      };

      if (lower.endsWith(".dmg")) {
        if (lower.indexOf("arm64") !== -1) {
          item.title = "macOS · Apple Silicon (M 系列)";
          item.desc = "DMG 安装映像，适用 M1 / M2 / M3 / M4 芯片";
          item.priority = 1;
          item.recommended = true;
        } else {
          item.title = "macOS · Intel 处理器";
          item.desc = "DMG 安装映像，适用 Intel 芯片 Mac";
          item.priority = 2;
        }
        groups.macos.push(item);
      } else if (lower.indexOf("darwin") !== -1 && lower.endsWith(".tar.gz")) {
        var isArm = lower.indexOf("arm64") !== -1;
        item.title = isArm ? "macOS 便携包 · Apple Silicon" : "macOS 便携包 · Intel";
        item.desc = "tar.gz 压缩包，解压即可运行";
        item.priority = isArm ? 3 : 4;
        groups.macos.push(item);
      } else if (lower.endsWith(".exe")) {
        var winArm = lower.indexOf("arm64") !== -1;
        item.title = winArm ? "Windows 安装程序 · ARM64" : "Windows 安装程序 · 64 位 (x64)";
        item.desc = "推荐大多数用户，自动创建开始菜单快捷方式";
        item.priority = winArm ? 2 : 1;
        item.recommended = !winArm;
        groups.windows.push(item);
      } else if (lower.indexOf("windows") !== -1 && lower.endsWith(".tar.gz")) {
        var wArm = lower.indexOf("arm64") !== -1;
        item.title = wArm ? "Windows 便携包 · ARM64" : "Windows 便携包 · 64 位 (x64)";
        item.desc = "免安装绿色压缩包";
        item.priority = wArm ? 4 : 3;
        groups.windows.push(item);
      } else if (lower.endsWith(".deb")) {
        var dArm = lower.indexOf("arm64") !== -1;
        item.title = dArm ? "Debian / Ubuntu (.deb) · ARM64" : "Debian / Ubuntu (.deb) · x64";
        item.desc = "适用于 Ubuntu、Debian、Linux Mint 等发行版";
        item.priority = dArm ? 2 : 1;
        item.recommended = !dArm;
        groups.linux.push(item);
      } else if (lower.endsWith(".rpm")) {
        var rArm = lower.indexOf("aarch64") !== -1 || lower.indexOf("arm64") !== -1;
        item.title = rArm ? "Fedora / openSUSE (.rpm) · ARM64" : "Fedora / openSUSE (.rpm) · x64";
        item.desc = "适用于 Fedora、RHEL、openSUSE 等发行版";
        item.priority = rArm ? 4 : 3;
        groups.linux.push(item);
      } else if (lower.indexOf("linux") !== -1 && lower.endsWith(".tar.gz")) {
        var lArm = lower.indexOf("arm64") !== -1;
        item.title = lArm ? "Linux 通用便携包 · ARM64" : "Linux 通用便携包 · x64";
        item.desc = "tar.gz 通用包，适用于 Arch 及其他发行版";
        item.priority = lArm ? 6 : 5;
        groups.linux.push(item);
      } else if (lower.endsWith(".apk")) {
        item.title = "Android 安装包 (.apk) · ARM64";
        item.desc = "适用于 Android 8.0 及以上主流手机，支持后台播放与锁屏控制";
        item.priority = 1;
        item.recommended = true;
        groups.android.push(item);
      }
    });

    Object.keys(groups).forEach(function (k) {
      groups[k].sort(function (a, b) {
        return a.priority - b.priority;
      });
    });
    return groups;
  }

  function pickPrimaryAsset(groups, client) {
    var list = groups[client.os] || [];
    for (var i = 0; i < list.length; i++) {
      if (list[i].recommended) return list[i];
    }
    return list[0] || null;
  }

  function initThemeToggle() {
    var btn = document.getElementById("theme-toggle");
    var meta = document.querySelector('meta[name="color-scheme"]');
    var lightMQ = window.matchMedia ? window.matchMedia("(prefers-color-scheme: light)") : null;
    if (!btn) return;

    function systemScheme() {
      return lightMQ && lightMQ.matches ? "light" : "dark";
    }

    function storedScheme() {
      try {
        var v = localStorage.getItem("color-scheme");
        if (v === "light" || v === "dark") return v;
      } catch (_) {}
      return null;
    }

    function resolvedScheme() {
      return storedScheme() || systemScheme();
    }

    function applyScheme(stored) {
      if (meta) meta.content = stored || "light dark";
      if (stored === "light" || stored === "dark") {
        document.documentElement.setAttribute("data-theme", stored);
      } else {
        document.documentElement.removeAttribute("data-theme");
      }
      var isLight = (stored || systemScheme()) === "light";
      btn.setAttribute("aria-label", isLight ? "切换到深色主题" : "切换到浅色主题");
      btn.innerHTML = isLight
        ? '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"></path></svg>'
        : '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="4"></circle><path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41"></path></svg>';
    }

    applyScheme(storedScheme());

    btn.addEventListener("click", function () {
      var target = resolvedScheme() === "light" ? "dark" : "light";
      var nextStored = target === systemScheme() ? null : target;
      try {
        if (nextStored) localStorage.setItem("color-scheme", nextStored);
        else localStorage.removeItem("color-scheme");
      } catch (_) {}
      document.documentElement.classList.add("is-theme-switching");
      applyScheme(nextStored);
      requestAnimationFrame(function () {
        requestAnimationFrame(function () {
          document.documentElement.classList.remove("is-theme-switching");
        });
      });
    });

    if (lightMQ && lightMQ.addEventListener) {
      lightMQ.addEventListener("change", function () {
        applyScheme(storedScheme());
      });
    }

    window.addEventListener("storage", function (e) {
      if (e.key === "color-scheme") {
        applyScheme(storedScheme());
      }
    });
  }

  function wireTablistKeyboard(tabs, onSelect) {
    var list = Array.prototype.slice.call(tabs);
    list.forEach(function (tab, idx) {
      tab.addEventListener("keydown", function (e) {
        var nextIdx = -1;
        if (e.key === "ArrowRight") nextIdx = (idx + 1) % list.length;
        else if (e.key === "ArrowLeft") nextIdx = (idx - 1 + list.length) % list.length;
        else if (e.key === "Home") nextIdx = 0;
        else if (e.key === "End") nextIdx = list.length - 1;
        if (nextIdx === -1) return;
        e.preventDefault();
        var target = list[nextIdx];
        onSelect(target);
        target.focus();
      });
    });
  }

  function initScrollHeader() {
    var header = document.getElementById("site-header");
    if (!header || document.body.getAttribute("data-page") === "join") return;
    function update() {
      if (window.scrollY > 18) {
        header.classList.add("is-scrolled");
      } else {
        header.classList.remove("is-scrolled");
      }
    }
    update();
    window.addEventListener("scroll", update, { passive: true });
  }

  function initHomeQuickJoin() {
    var form = document.getElementById("home-join-form");
    var input = document.getElementById("home-room-code");
    var errEl = document.getElementById("home-join-error");
    if (!form || !input) return;

    input.addEventListener("input", function () {
      if (errEl) errEl.textContent = "";
    });

    form.addEventListener("submit", function (e) {
      e.preventDefault();
      var code = parseRoomCode(input.value);
      if (!code) {
        if (errEl) errEl.textContent = "请输入有效的 6 位房间号或完整邀请口令";
        input.focus();
        return;
      }
      window.location.href = "/join/" + encodeURIComponent(code);
    });
  }

  function renderDownloadList(groups, osKey) {
    var container = document.getElementById("download-list");
    if (!container) return;
    var items = groups[osKey] || [];
    container.innerHTML = "";
    if (!items.length) {
      var empty = document.createElement("div");
      empty.className = "download-status";
      empty.textContent = "当前平台暂无可用安装包，请前往 GitHub Releases 查看。";
      container.appendChild(empty);
      return;
    }

    items.forEach(function (item) {
      var row = document.createElement("div");
      row.className = "download-row" + (item.recommended ? " is-recommended" : "");

      var info = document.createElement("div");
      info.className = "download-info";

      var nameEl = document.createElement("div");
      nameEl.className = "download-name";
      nameEl.textContent = item.title;

      var descEl = document.createElement("div");
      descEl.className = "download-desc";
      descEl.textContent = item.desc;

      info.appendChild(nameEl);
      info.appendChild(descEl);

      var actions = document.createElement("div");
      actions.className = "download-actions";

      var sizeEl = document.createElement("span");
      sizeEl.className = "download-size";
      sizeEl.textContent = formatSize(item.size);

      var link = document.createElement("a");
      link.className = "download-btn";
      link.href = item.url;
      link.textContent = item.recommended ? "直接下载" : "下载";

      actions.appendChild(sizeEl);
      actions.appendChild(link);
      row.appendChild(info);
      row.appendChild(actions);
      container.appendChild(row);
    });
  }

  function renderChangelog(data) {
    var block = document.getElementById("changelog-block");
    var dateEl = document.getElementById("changelog-date");
    var listEl = document.getElementById("changelog-items");
    if (!block || !listEl) return;

    var body = (data && data.body) || "";
    var lines = body
      .split(/\r?\n/)
      .map(function (line) {
        return line.replace(/^\s*[-*]\s+/, "").trim();
      })
      .filter(Boolean);

    if (!lines.length) return;
    if (dateEl) dateEl.textContent = formatDate(data.published_at);
    listEl.innerHTML = "";
    lines.forEach(function (line) {
      var li = document.createElement("li");
      li.textContent = line;
      listEl.appendChild(li);
    });
    block.hidden = false;
  }

  function fetchReleaseData() {
    return fetch(RELEASE_API, { cache: "no-cache" }).then(function (resp) {
      if (!resp.ok) throw new Error("HTTP " + resp.status);
      return resp.json();
    });
  }

  function initDownloads() {
    var downloadList = document.getElementById("download-list");
    var heroBtn = document.getElementById("hero-download-btn");
    var heroLabel = document.getElementById("hero-download-label");
    var heroMeta = document.getElementById("hero-download-meta");
    var osTabs = document.querySelectorAll("[data-os]");
    var joinDl = document.getElementById("join-download-link");

    var client = detectClientOS();
    var currentOS = client.os;
    var cachedGroups = null;

    function selectOS(osKey, fromUser) {
      currentOS = osKey;
      osTabs.forEach(function (tab) {
        var active = tab.getAttribute("data-os") === osKey;
        tab.setAttribute("aria-selected", active ? "true" : "false");
        tab.setAttribute("tabindex", active ? "0" : "-1");
        if (active) {
          var parent = tab.parentElement;
          var scrollable = parent && parent.scrollWidth > parent.clientWidth + 1;
          if (scrollable) {
            if (fromUser && tab.scrollIntoView) {
              tab.scrollIntoView({ block: "nearest", inline: "nearest" });
            } else if (parent) {
              parent.scrollLeft = Math.max(0, tab.offsetLeft - 8);
            }
          }
        }
      });
      if (cachedGroups) {
        renderDownloadList(cachedGroups, osKey);
      }
    }

    osTabs.forEach(function (tab) {
      tab.addEventListener("click", function () {
        selectOS(tab.getAttribute("data-os"), true);
      });
    });
    if (osTabs.length) {
      wireTablistKeyboard(osTabs, function (tab) {
        selectOS(tab.getAttribute("data-os"), true);
      });
      selectOS(currentOS, false);
    }

    function load() {
      if (downloadList) {
        downloadList.innerHTML = '<div class="download-status">正在获取最新安装包信息…</div>';
      }
      fetchReleaseData()
        .then(function (data) {
          cachedGroups = classifyAssets(data.assets);
          var primary = pickPrimaryAsset(cachedGroups, client);

          if (primary && heroBtn && heroLabel) {
            heroBtn.href = primary.url;
            heroLabel.textContent = "下载 " + client.label + " 版";
            if (heroMeta) {
              heroMeta.textContent = primary.title + " · " + formatSize(primary.size);
            }
          }
          if (primary && joinDl) {
            joinDl.href = primary.url;
            joinDl.textContent = "下载 " + client.label + " 版 (" + formatSize(primary.size) + ")";
          }
          if (downloadList) {
            renderDownloadList(cachedGroups, currentOS);
          }
          renderChangelog(data);
        })
        .catch(function () {
          if (heroBtn) heroBtn.href = GITHUB_RELEASES;
          if (!downloadList) return;
          downloadList.innerHTML = "";
          var status = document.createElement("div");
          status.className = "download-status";

          var msg = document.createElement("span");
          msg.textContent = "暂时无法拉取镜像列表，可稍后重试或直接前往 GitHub Releases 下载。";

          var retryBtn = document.createElement("button");
          retryBtn.type = "button";
          retryBtn.className = "download-btn";
          retryBtn.textContent = "重新加载";
          retryBtn.addEventListener("click", load);

          status.appendChild(msg);
          status.appendChild(retryBtn);
          downloadList.appendChild(status);
        });
    }

    load();
  }

  function copyText(text) {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      return navigator.clipboard.writeText(text).catch(function () {
        return legacyCopy(text);
      });
    }
    return legacyCopy(text);
  }

  function legacyCopy(text) {
    return new Promise(function (resolve, reject) {
      var prevFocus = document.activeElement;
      var ta = document.createElement("textarea");
      ta.value = text;
      ta.setAttribute("readonly", "");
      ta.style.cssText = "position:fixed;inset-block-start:0;opacity:0";
      document.body.appendChild(ta);
      ta.select();
      try {
        var ok = document.execCommand("copy");
        document.body.removeChild(ta);
        if (prevFocus && prevFocus.focus) prevFocus.focus({ preventScroll: true });
        if (ok) resolve();
        else reject(new Error("copy failed"));
      } catch (err) {
        document.body.removeChild(ta);
        if (prevFocus && prevFocus.focus) prevFocus.focus({ preventScroll: true });
        reject(err);
      }
    });
  }

  function initJoinPage() {
    if (document.body.getAttribute("data-page") !== "join") return;

    var readyView = document.getElementById("join-ready-view");
    var manualForm = document.getElementById("join-manual-form");
    var manualInput = document.getElementById("join-manual-input");
    var manualErr = document.getElementById("join-manual-error");
    var codeValueEl = document.getElementById("join-code-value");
    var codeHintEl = document.getElementById("join-code-hint");
    var trackLineEl = document.getElementById("join-track-line");
    var noticeEl = document.getElementById("join-inapp-notice");
    var actionsEl = document.getElementById("join-actions");
    var openBtn = document.getElementById("join-open-app-btn");
    var copyBtn = document.getElementById("join-copy-btn");
    var feedbackEl = document.getElementById("join-feedback");
    var switchManualBtn = document.getElementById("join-switch-manual-btn");
    var subtitleEl = document.getElementById("join-subtitle");

    var params = new URLSearchParams(window.location.search);
    var pathMatch = window.location.pathname.match(/^\/join\/([^/?#]+)/i);
    var rawCode = (pathMatch && decodeURIComponent(pathMatch[1])) || params.get("code") || "";
    var trackTitle = (params.get("title") || "").trim();
    var activeCode = parseRoomCode(rawCode);

    var ua = navigator.userAgent || "";
    var isInAppBrowser = /MicroMessenger|QQ\/|Weibo|DingTalk/i.test(ua);

    function buildInviteText(code) {
      var base = trackTitle
        ? "来 MyBilibili 一起听《" + trackTitle + "》吧！房间号：" + code
        : "来 MyBilibili 一起听歌吧！房间号：" + code;
      return base + "（复制后在「一起听」中一键粘贴加入）";
    }

    function buildDeepLink(code) {
      return "mybilibili://room/" + encodeURIComponent(code);
    }

    var feedbackTimer = null;
    var lastFeedbackText = "";
    var codeHintTimer = null;

    function setFeedback(text, kind) {
      if (!feedbackEl) return;
      clearTimeout(feedbackTimer);
      var msg = text || "";
      if (msg && msg === lastFeedbackText) {
        msg += "\u00A0";
      }
      lastFeedbackText = msg;
      feedbackEl.textContent = msg;
      feedbackEl.classList.toggle("is-warn", kind === "warn");
      feedbackEl.classList.toggle("is-info", kind === "info");
      if (msg) {
        feedbackTimer = setTimeout(function () {
          feedbackEl.textContent = "";
          lastFeedbackText = "";
        }, 4500);
      }
    }

    function applyActionHierarchy() {
      if (!actionsEl || !openBtn || !copyBtn) return;
      if (isInAppBrowser) {
        copyBtn.classList.remove("btn-secondary");
        copyBtn.classList.add("btn-primary");
        openBtn.classList.remove("btn-primary");
        openBtn.classList.add("btn-secondary");
        actionsEl.insertBefore(copyBtn, openBtn);
      } else {
        openBtn.classList.remove("btn-secondary");
        openBtn.classList.add("btn-primary");
        copyBtn.classList.remove("btn-primary");
        copyBtn.classList.add("btn-secondary");
        actionsEl.insertBefore(openBtn, copyBtn);
      }
    }

    function showReady(code) {
      activeCode = code;
      if (manualForm) manualForm.hidden = true;
      if (readyView) readyView.hidden = false;
      if (codeHintEl) {
        clearTimeout(codeHintTimer);
        codeHintEl.textContent = "点击复制";
        codeHintEl.classList.remove("is-copied");
      }
      if (codeValueEl) {
        codeValueEl.setAttribute("aria-label", "房间号 " + code + "，点击复制");
        codeValueEl.innerHTML = "";
        for (var i = 0; i < code.length; i++) {
          var slot = document.createElement("span");
          slot.className = "room-code-slot";
          slot.textContent = code.charAt(i);
          codeValueEl.appendChild(slot);
        }
      }
      if (subtitleEl) subtitleEl.textContent = "打开客户端即可同步当前队列与播放进度。";
      if (trackLineEl) {
        if (trackTitle) {
          trackLineEl.textContent = "正在播放：《" + trackTitle + "》";
          trackLineEl.hidden = false;
        } else {
          trackLineEl.hidden = true;
        }
      }
      if (noticeEl) {
        noticeEl.hidden = !isInAppBrowser;
      }
      applyActionHierarchy();
      setFeedback("", "");
      document.title = "房间 " + code + " · 加入一起听 · MyBilibili";
    }

    function showManual() {
      if (readyView) readyView.hidden = true;
      if (manualForm) manualForm.hidden = false;
      if (subtitleEl) subtitleEl.textContent = "输入房间号或粘贴口令，生成一键加入卡片。";
    }

    function copyRoomCode() {
      if (!activeCode) return;
      copyText(activeCode)
        .then(function () {
          setFeedback("已复制房间号 " + activeCode, "success");
          if (codeHintEl) {
            clearTimeout(codeHintTimer);
            codeHintEl.textContent = "已复制";
            codeHintEl.classList.add("is-copied");
            codeHintTimer = setTimeout(function () {
              codeHintEl.textContent = "点击复制";
              codeHintEl.classList.remove("is-copied");
            }, 2400);
          }
        })
        .catch(function () {
          setFeedback("复制受限，请直接记下上方 6 位房间号：" + activeCode, "warn");
        });
    }

    if (activeCode) {
      showReady(activeCode);
    } else {
      showManual();
    }

    if (codeValueEl) {
      codeValueEl.addEventListener("click", function () {
        var sel = window.getSelection ? window.getSelection().toString() : "";
        if (sel) return;
        copyRoomCode();
      });
      codeValueEl.addEventListener("keydown", function (e) {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          copyRoomCode();
        }
      });
      codeValueEl.addEventListener("copy", function (e) {
        if (activeCode && e.clipboardData) {
          e.clipboardData.setData("text/plain", activeCode);
          e.preventDefault();
        }
      });
    }

    if (openBtn) {
      openBtn.addEventListener("click", function () {
        if (!activeCode) return;
        setFeedback("正在尝试唤起 MyBilibili… 若未自动打开，可点击「复制邀请口令」手动加入。", "info");
        window.location.href = buildDeepLink(activeCode);
      });
    }

    if (copyBtn) {
      copyBtn.addEventListener("click", function () {
        if (!activeCode) return;
        copyText(buildInviteText(activeCode))
          .then(function () {
            setFeedback("已复制邀请口令，切回 MyBilibili 粘贴即可加入", "success");
          })
          .catch(function () {
            setFeedback("复制受限，请直接记下上方 6 位房间号：" + activeCode, "warn");
          });
      });
    }

    if (switchManualBtn) {
      switchManualBtn.addEventListener("click", function () {
        showManual();
        if (manualErr) manualErr.textContent = "";
        if (manualInput) {
          manualInput.value = "";
          manualInput.focus();
        }
      });
    }

    if (manualForm && manualInput) {
      manualInput.addEventListener("input", function () {
        if (manualErr) manualErr.textContent = "";
      });
      manualForm.addEventListener("submit", function (e) {
        e.preventDefault();
        var code = parseRoomCode(manualInput.value);
        if (!code) {
          if (manualErr) manualErr.textContent = "未识别到有效的 6 位房间号，请检查后重试";
          manualInput.focus();
          return;
        }
        if (code !== activeCode) {
          trackTitle = "";
        }
        if (window.history && window.history.replaceState) {
          window.history.replaceState(null, "", "/join/" + encodeURIComponent(code));
        }
        showReady(code);
      });
    }
  }

  initThemeToggle();
  initScrollHeader();
  initHomeQuickJoin();
  initDownloads();
  initJoinPage();
})();
