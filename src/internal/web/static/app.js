(() => {
  'use strict';

  const API_BASE = (() => {
    const p = window.location.pathname;
    const idx = p.indexOf('/index.cgi');
    if (idx >= 0) {
      return p.slice(0, idx + '/index.cgi'.length);
    }
    return '';
  })();

  const IMAGE_EXTS = new Set(['.png', '.jpg', '.jpeg', '.gif', '.webp', '.svg', '.bmp', '.avif']);

  const state = {
    hasPassword: true,
    authenticated: false,
    vaults: [],
    activeVault: null,
    summary: null,
    expandedFolders: new Set(),
    treeFilter: '',
    tabs: [],
    activeTabId: null,
    theme: localStorage.getItem('fnos_obs_theme') || 'dark',
    fsParentPath: '',
    appearanceInfo: null,
    appearancePrefs: null,
  };

  const $ = (sel) => document.querySelector(sel);
  const $$ = (sel) => Array.from(document.querySelectorAll(sel));

  function applyTheme(theme) {
    state.theme = theme;
    document.documentElement.setAttribute('data-theme', theme);
    document.body.classList.toggle('theme-dark', theme === 'dark');
    document.body.classList.toggle('theme-light', theme === 'light');
    localStorage.setItem('fnos_obs_theme', theme);
  }

  let toastTimer = null;
  function showToast(msg) {
    const el = $('#toast');
    el.textContent = msg;
    el.classList.remove('hidden');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => el.classList.add('hidden'), 2600);
  }

  async function api(path, opts = {}) {
    const headers = Object.assign({}, opts.headers || {});
    if (opts.json !== undefined) {
      headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(opts.json);
      delete opts.json;
    }
    const resp = await fetch(API_BASE + path, Object.assign({ credentials: 'same-origin' }, opts, { headers }));
    let data = null;
    const ct = resp.headers.get('content-type') || '';
    if (ct.includes('application/json')) {
      data = await resp.json();
    } else {
      const txt = await resp.text();
      data = { error: txt || resp.statusText };
    }
    if (resp.status === 401 && !path.startsWith('/api/auth/login')) {
      if (data && data.needLogin) {
        showAuthScreen(data.needSetup ? false : true);
      }
    }
    if (!resp.ok) {
      const err = new Error((data && data.error) || `请求失败 (${resp.status})`);
      err.status = resp.status;
      err.payload = data;
      throw err;
    }
    return data;
  }

  function escapeHTML(str) {
    return String(str || '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function slugifyHeading(text) {
    return String(text || '')
      .trim()
      .toLowerCase()
      .replace(/[^\p{L}\p{N}\-_ ]+/gu, '')
      .replace(/\s+/g, '-');
  }

  // ==================== Auth Flow ====================
  function showAuthScreen(hasPassword) {
    state.hasPassword = hasPassword;
    state.authenticated = false;
    $('#app-shell').classList.add('hidden');
    $('#vault-modal').classList.add('hidden');
    $('#pwd-modal').classList.add('hidden');
    $('#auth-screen').classList.remove('hidden');
    $('#auth-error').classList.add('hidden');
    $('#auth-password').value = '';

    if (!hasPassword) {
      $('#auth-title').textContent = '设置初始访问密码';
      $('#auth-subtitle').textContent = '首次打开，请设置你的 Obsidian 独立访问密码（至少 4 位）';
      $('#auth-submit-btn').textContent = '保存并进入';
    } else {
      $('#auth-title').textContent = '解锁 Obsidian';
      $('#auth-subtitle').textContent = '请输入独立访问密码以访问你的飞牛笔记库';
      $('#auth-submit-btn').textContent = '解锁进入';
    }
    setTimeout(() => $('#auth-password').focus(), 60);
  }

  async function checkBootstrap() {
    applyTheme(state.theme);
    try {
      const status = await api('/api/auth/status');
      if (!status.authenticated) {
        showAuthScreen(status.hasPassword);
        return;
      }
      enterWorkspace();
    } catch (e) {
      showAuthScreen(true);
    }
  }

  async function enterWorkspace() {
    state.authenticated = true;
    $('#auth-screen').classList.add('hidden');
    $('#app-shell').classList.remove('hidden');
    await refreshVaultListAndLoad();
  }

  // ==================== Vault Management ====================
  async function refreshVaultListAndLoad() {
    try {
      const data = await api('/api/vaults');
      state.vaults = data.vaults || [];
      const activeId = data.activeVaultId;
      state.activeVault = state.vaults.find((v) => v.id === activeId) || state.vaults[0] || null;

      if (!state.activeVault) {
        $('#current-vault-name').textContent = '点击绑定 Vault';
        $('#file-tree').innerHTML = '<div class="empty-hint">尚未绑定 Vault 目录</div>';
        renderVaultModalContent(data);
        $('#vault-modal').classList.remove('hidden');
        return;
      }

      $('#current-vault-name').textContent = state.activeVault.name;
      await loadVaultTree(true);
      await loadVaultAppearance();
    } catch (e) {
      showToast(e.message);
    }
  }

  async function openVaultModal() {
    $('#vault-modal-error').classList.add('hidden');
    $('#vault-modal').classList.remove('hidden');
    try {
      const data = await api('/api/vaults');
      state.vaults = data.vaults || [];
      renderVaultModalContent(data);
    } catch (e) {
      showVaultModalError(e.message);
    }
  }

  function showVaultModalError(msg) {
    const el = $('#vault-modal-error');
    el.textContent = msg;
    el.classList.remove('hidden');
  }

  function renderVaultModalContent(data) {
    const boundEl = $('#bound-vaults-list');
    const vaults = data.vaults || [];
    const activeId = data.activeVaultId;

    if (vaults.length === 0) {
      boundEl.innerHTML = '<div class="empty-hint">暂未绑定任何 Vault，请从下方选择或粘贴飞牛路径绑定</div>';
    } else {
      boundEl.innerHTML = vaults.map((v) => {
        const isCur = v.id === activeId;
        return `
          <div class="vault-card ${isCur ? 'current' : ''}">
            <div class="vault-card-info">
              <div class="vault-card-name">
                <span>${escapeHTML(v.name)}</span>
                ${isCur ? '<span class="badge badge-obs">当前使用</span>' : ''}
              </div>
              <div class="vault-card-path">${escapeHTML(v.path)}</div>
            </div>
            <div style="display:flex;gap:6px;flex-shrink:0;">
              ${!isCur ? `<button class="btn btn-sm btn-primary" data-select-vault="${escapeHTML(v.id)}">切换</button>` : ''}
              <button class="btn btn-sm btn-secondary" data-rename-vault="${escapeHTML(v.id)}" data-vault-name="${escapeHTML(v.name)}">重命名</button>
              <button class="btn btn-sm btn-secondary" data-remove-vault="${escapeHTML(v.id)}" data-vault-name="${escapeHTML(v.name)}">移除</button>
            </div>
          </div>`;
      }).join('');
    }

    const boundPaths = new Set(vaults.map((v) => v.path));
    const candidates = (data.candidates || []).filter((c) => !boundPaths.has(c.path));
    const candSec = $('#candidates-sec');
    const candEl = $('#candidate-vaults-list');
    if (candidates.length === 0) {
      candSec.classList.add('hidden');
    } else {
      candSec.classList.remove('hidden');
      candEl.innerHTML = candidates.map((c) => `
        <div class="vault-card">
          <div class="vault-card-info">
            <div class="vault-card-name">
              <span>${escapeHTML(c.name)}</span>
              ${c.hasObsidian ? '<span class="badge badge-obs">检测到 .obsidian</span>' : ''}
              <span class="badge ${c.writable ? 'badge-rw' : 'badge-ro'}">${c.writable ? '可读写' : '只读'}</span>
              <span class="badge">${c.noteCount} 篇笔记</span>
            </div>
            <div class="vault-card-path">${escapeHTML(c.path)}</div>
          </div>
          <button class="btn btn-sm btn-primary" data-bind-candidate="${escapeHTML(c.path)}">添加并切换</button>
        </div>
      `).join('');
    }

    if (!$('#vault-path-input').value && (data.roots || []).length > 0) {
      $('#vault-path-input').value = data.roots[0];
    }
  }

  function hasUnsavedTabs() {
    return state.tabs.some((t) => t.type === 'note' && t.content !== t.savedContent);
  }

  async function confirmSwitchIfDirty() {
    if (!hasUnsavedTabs()) return true;
    const dirtyNames = state.tabs
      .filter((t) => t.type === 'note' && t.content !== t.savedContent)
      .map((t) => t.title || t.path)
      .join('、');
    return await openConfirmModal({
      title: '切换 Vault',
      message: '当前笔记库还有尚未保存的修改，切换后未保存的内容将会丢失，确定继续吗？',
      target: dirtyNames,
      confirmText: '放弃修改并切换',
    });
  }

  function closeVaultSwitcherMenu() {
    const menu = $('#vault-switcher-menu');
    if (menu) menu.classList.add('hidden');
  }

  function renderVaultSwitcherMenu() {
    const menu = $('#vault-switcher-menu');
    if (!menu) return;
    const vaults = state.vaults || [];
    const activeId = state.activeVault ? state.activeVault.id : '';
    let html = '';
    if (vaults.length === 0) {
      html += '<div class="empty-hint" style="padding:10px 8px;">暂无已保存的 Vault</div>';
    } else {
      html += vaults.map((v) => {
        const isCur = v.id === activeId;
        return `
          <button type="button" class="vault-switcher-item ${isCur ? 'active' : ''}" data-quick-vault="${escapeHTML(v.id)}">
            <div class="vault-switcher-info">
              <div class="vault-switcher-name">${escapeHTML(v.name)}</div>
              <div class="vault-switcher-path" title="${escapeHTML(v.path)}">${escapeHTML(v.path)}</div>
            </div>
            ${isCur ? '<span class="vault-switcher-check">✓</span>' : ''}
          </button>`;
      }).join('');
    }
    html += '<div class="vault-switcher-sep"></div>';
    html += '<button type="button" class="vault-switcher-action" id="btn-manage-vaults-menu">＋ 添加 / 管理 Vault…</button>';
    menu.innerHTML = html;
  }

  async function toggleVaultSwitcherMenu(ev) {
    ev.stopPropagation();
    const menu = $('#vault-switcher-menu');
    if (!menu) return;
    if (!menu.classList.contains('hidden')) {
      closeVaultSwitcherMenu();
      return;
    }
    try {
      const data = await api('/api/vaults');
      state.vaults = data.vaults || [];
      if (data.activeVaultId) {
        const found = state.vaults.find((v) => v.id === data.activeVaultId);
        if (found) state.activeVault = found;
      }
    } catch (_) {}
    renderVaultSwitcherMenu();
    menu.classList.remove('hidden');
  }

  async function switchToVault(vaultId) {
    closeVaultSwitcherMenu();
    if (state.activeVault && state.activeVault.id === vaultId) return;
    if (!(await confirmSwitchIfDirty())) return;
    try {
      await api('/api/vaults/select', { method: 'POST', json: { id: vaultId } });
      $('#vault-modal').classList.add('hidden');
      state.tabs = [];
      state.activeTabId = null;
      await refreshVaultListAndLoad();
      if (state.activeVault) {
        showToast(`已切换到：${state.activeVault.name}`);
      }
    } catch (e) {
      showVaultModalError(e.message);
      showToast(e.message);
    }
  }

  async function bindVaultByPath(dirPath) {
    $('#vault-modal-error').classList.add('hidden');
    if (!(await confirmSwitchIfDirty())) return;
    try {
      const res = await api('/api/vaults', {
        method: 'POST',
        json: { path: dirPath },
      });
      state.activeVault = res.vault;
      $('#vault-modal').classList.add('hidden');
      showToast(`已保存并切换到笔记库：${res.vault.name}`);
      state.tabs = [];
      state.activeTabId = null;
      await refreshVaultListAndLoad();
    } catch (e) {
      showVaultModalError(e.message);
    }
  }

  async function browseFSPath(dirPath) {
    $('#vault-modal-error').classList.add('hidden');
    try {
      const res = await api('/api/fs/browse?path=' + encodeURIComponent(dirPath));
      $('#vault-path-input').value = res.path || dirPath;
      state.fsParentPath = res.parent || '';
      const box = $('#fs-browser-box');
      box.classList.remove('hidden');
      $('#fs-current-path').textContent = `${res.path} ${res.isVault ? '（检测到 .obsidian 库）' : ''}`;
      const listEl = $('#fs-entries-list');
      const entries = res.entries || [];
      if (entries.length === 0) {
        listEl.innerHTML = '<div class="empty-hint">该目录下没有子文件夹，可直接点击上方「绑定此目录为 Vault」</div>';
      } else {
        listEl.innerHTML = entries.map((ent) => `
          <div class="fs-entry">
            <div class="fs-entry-name" data-browse-sub="${escapeHTML(ent.path)}">
              <span>📁 ${escapeHTML(ent.name)}</span>
              ${ent.isVault ? '<span class="badge badge-obs">Obsidian 库</span>' : ''}
              ${ent.readable ? `<span class="badge ${ent.writable ? 'badge-rw' : 'badge-ro'}">${ent.writable ? '读写' : '只读'}</span>` : '<span class="badge badge-ro">未授权</span>'}
            </div>
            ${ent.readable ? `<button class="btn btn-sm btn-primary" data-bind-sub="${escapeHTML(ent.path)}">选为 Vault</button>` : ''}
          </div>
        `).join('');
      }
    } catch (e) {
      showVaultModalError(e.message);
    }
  }

  // ==================== File Tree, Search & Tags ====================
  async function loadVaultTree(restoreSessionTabs = false) {
    if (!state.activeVault) return;
    try {
      const res = await api('/api/tree');
      state.activeVault = res.vault;
      state.summary = res.summary;
      $('#current-vault-name').textContent = state.activeVault.name;
      const rwText = state.summary.writable ? '读写已授权' : '当前仅只读权限';
      $('#vault-stats').textContent = `${state.summary.noteCount} 篇笔记 · ${state.summary.attachmentCount} 个附件 · ${rwText}`;

      if (restoreSessionTabs) {
        loadExpandedFolders();
      }
      renderFileTree();
      renderTagsPanel();

      if (restoreSessionTabs) {
        restoreTabsFromStorage();
      } else {
        renderTabsBar();
      }
    } catch (e) {
      $('#file-tree').innerHTML = `<div class="empty-hint">${escapeHTML(e.message)}</div>`;
      showToast(e.message);
    }
  }

  function expandedStorageKey() {
    return state.activeVault ? 'fnos_obs_expanded_' + state.activeVault.id : '';
  }

  function loadExpandedFolders() {
    state.expandedFolders = new Set();
    const key = expandedStorageKey();
    if (!key) return;
    try {
      const raw = localStorage.getItem(key);
      if (raw) {
        const arr = JSON.parse(raw);
        if (Array.isArray(arr)) {
          state.expandedFolders = new Set(arr.filter((x) => typeof x === 'string'));
        }
      }
    } catch (_) {}
  }

  function saveExpandedFolders() {
    const key = expandedStorageKey();
    if (!key) return;
    try {
      localStorage.setItem(key, JSON.stringify(Array.from(state.expandedFolders)));
    } catch (_) {}
  }

  function collectAllFolderPaths(nodes = (state.summary && state.summary.tree) || [], out = []) {
    for (const node of nodes) {
      if (node.type === 'folder') {
        out.push(node.path);
        if (node.children) collectAllFolderPaths(node.children, out);
      }
    }
    return out;
  }

  function areAllFoldersExpanded() {
    const all = collectAllFolderPaths();
    if (all.length === 0) return false;
    return all.every((p) => state.expandedFolders.has(p));
  }

  function updateExpandToggleButton() {
    const btn = $('#btn-toggle-expand-all');
    if (!btn) return;
    const allExpanded = areAllFoldersExpanded();
    btn.title = allExpanded ? '全部折叠' : '全部展开';
    btn.textContent = allExpanded ? '⊟' : '⊞';
  }

  function toggleExpandAllFolders() {
    const all = collectAllFolderPaths();
    if (all.length === 0) return;
    if (areAllFoldersExpanded()) {
      state.expandedFolders.clear();
    } else {
      state.expandedFolders = new Set(all);
    }
    saveExpandedFolders();
    renderFileTree();
  }

  function expandAncestors(itemPath) {
    if (!itemPath || !itemPath.includes('/')) return;
    const parts = itemPath.split('/');
    parts.pop();
    let cur = '';
    for (const p of parts) {
      cur = cur ? cur + '/' + p : p;
      state.expandedFolders.add(cur);
    }
    saveExpandedFolders();
  }

  function renderFileTree() {
    const container = $('#file-tree');
    if (!state.summary || !state.summary.tree) {
      container.innerHTML = '<div class="empty-hint">空目录</div>';
      updateExpandToggleButton();
      return;
    }
    const filter = state.treeFilter.trim().toLowerCase();
    const activeTab = getActiveTab();
    const activePath = activeTab ? activeTab.path : '';

    function renderNodes(nodes) {
      let html = '';
      for (const node of nodes) {
        if (node.type === 'folder') {
          const childHTML = renderNodes(node.children || []);
          if (filter && !childHTML && !node.name.toLowerCase().includes(filter)) {
            continue;
          }
          const isCollapsed = !filter && !state.expandedFolders.has(node.path);
          html += `
            <div class="tree-folder">
              <div class="tree-row" data-folder-path="${escapeHTML(node.path)}">
                <span class="tree-arrow">${isCollapsed ? '▶' : '▼'}</span>
                <span class="tree-label">📁 ${escapeHTML(node.name)}</span>
              </div>
              <div class="tree-children ${isCollapsed ? 'hidden' : ''}">${childHTML}</div>
            </div>`;
        } else {
          if (filter && !node.path.toLowerCase().includes(filter)) {
            continue;
          }
          if (node.type !== 'note' && node.type !== 'image') {
            continue;
          }
          const isCurrent = node.path === activePath;
          const displayName = node.type === 'note' ? node.name.replace(/\.md$/i, '') : node.name;
          const icon = node.type === 'note' ? '📄' : '🖼️';
          const extBadge = node.type === 'image' ? `<span class="tree-ext-badge">图片</span>` : '';
          html += `
            <div class="tree-row ${isCurrent ? 'active' : ''}" data-file-path="${escapeHTML(node.path)}" data-file-type="${node.type}">
              <span class="tree-arrow"></span>
              <span class="tree-label" title="${escapeHTML(node.path)}">${icon} ${escapeHTML(displayName)}</span>
              ${extBadge}
            </div>`;
        }
      }
      return html;
    }

    const out = renderNodes(state.summary.tree);
    container.innerHTML = out || '<div class="empty-hint">无匹配笔记</div>';
    updateExpandToggleButton();
  }

  function renderTagsPanel() {
    const el = $('#tags-list');
    const tagsMap = (state.summary && state.summary.tags) || {};
    const entries = Object.entries(tagsMap).sort((a, b) => b[1] - a[1]);
    if (entries.length === 0) {
      el.innerHTML = '<div class="empty-hint">当前库中未检测到 #标签</div>';
      return;
    }
    el.innerHTML = entries.map(([tag, count]) => `
      <span class="tag-chip" data-tag="${escapeHTML(tag)}">#${escapeHTML(tag)} <span class="tag-count">${count}</span></span>
    `).join('');
  }

  function openTagSearch(tag) {
    const clean = String(tag || '').replace(/^#/, '').trim();
    if (!clean) return;
    $('#left-sidebar').classList.remove('collapsed');
    if (window.innerWidth <= 860) {
      closeMobileDrawers();
      $('#left-sidebar').classList.add('mobile-open');
      $('#drawer-backdrop').classList.remove('hidden');
    }
    switchSidebarTab('search');
    const q = '#' + clean;
    $('#global-search-input').value = q;
    runGlobalSearch(q);
  }

  let cmEditor = null;
  let previewDebounce = null;
  let scrollSyncSource = null;
  let scrollSyncTimer = null;

  function syncScrollRatio(fromEl, toEl, sourceName) {
    const tab = getActiveTab();
    if (!tab || tab.mode !== 'split') return;
    if (scrollSyncSource && scrollSyncSource !== sourceName) return;
    const fromMax = fromEl.scrollHeight - fromEl.clientHeight;
    const toMax = toEl.scrollHeight - toEl.clientHeight;
    if (fromMax <= 0 || toMax <= 0) return;
    scrollSyncSource = sourceName;
    toEl.scrollTop = (fromEl.scrollTop / fromMax) * toMax;
    clearTimeout(scrollSyncTimer);
    scrollSyncTimer = setTimeout(() => { scrollSyncSource = null; }, 60);
  }

  async function handleWikiLinkClick(rawLink, ev) {
    const tab = getActiveTab();
    try {
      const res = await api(
        `/api/resolve?link=${encodeURIComponent(rawLink)}&from=${encodeURIComponent((tab && tab.path) || '')}`
      );
      if (res.exists) {
        await openFileInTab(res.path, 'note', {
          forceNewTab: Boolean(ev && (ev.ctrlKey || ev.metaKey)),
          heading: res.heading || '',
        });
      } else if (confirm(`笔记「${res.path}」尚不存在，是否立即创建？`)) {
        await api('/api/note', {
          method: 'POST',
          json: {
            path: res.path,
            type: 'note',
            content: `# ${res.path.split('/').pop().replace(/\.md$/i, '')}\n\n`,
          },
        });
        await loadVaultTree(false);
        await openFileInTab(res.path, 'note', { forceNewTab: true });
      }
    } catch (e) {
      showToast(e.message);
    }
  }

  function ensureCMEditor() {
    if (cmEditor) return cmEditor;
    const mount = $('#cm-editor-mount');
    if (!mount || !window.FnObsidianCM) return null;
    cmEditor = window.FnObsidianCM.createEditor(mount, {
      initialDoc: '',
      livePreview: true,
      resolveImageUrl(rawTarget) {
        const tab = getActiveTab();
        const from = (tab && tab.path) || '';
        return `${API_BASE}/api/attachment?target=${encodeURIComponent(rawTarget)}&from=${encodeURIComponent(from)}`;
      },
      onChange(nextText) {
        const tab = getActiveTab();
        if (!tab || tab.type !== 'note') return;
        tab.content = nextText;
        renderTabsBar();
        const isDirty = tab.content !== tab.savedContent;
        $('#btn-save-note').classList.remove('hidden');
        $('#btn-save-note').textContent = isDirty ? '保存 *' : '已保存';
        if (tab.mode === 'split') {
          clearTimeout(previewDebounce);
          previewDebounce = setTimeout(() => renderPreviewAndOutline(tab), 120);
        }
      },
      onPasteImage(file) {
        uploadAndInsertImage(file);
      },
      onTagClick(tag) {
        openTagSearch(tag);
      },
      onWikiLinkClick(target, ev) {
        handleWikiLinkClick(target, ev);
      },
      onSave() {
        saveActiveNote();
      },
    });
    const editorScroller = cmEditor.getScrollDOM();
    const previewScroller = $('#preview-scroll-pane');
    if (editorScroller && previewScroller) {
      editorScroller.addEventListener('scroll', () => {
        syncScrollRatio(editorScroller, previewScroller, 'editor');
      }, { passive: true });
      previewScroller.addEventListener('scroll', () => {
        syncScrollRatio(previewScroller, editorScroller, 'preview');
      }, { passive: true });
    }
    return cmEditor;
  }

  async function runGlobalSearch(q) {
    const query = q.trim();
    const resEl = $('#search-results');
    if (!query) {
      resEl.innerHTML = '<div class="empty-hint">输入关键词搜索全库笔记</div>';
      return;
    }
    resEl.innerHTML = '<div class="empty-hint">检索中...</div>';
    try {
      const data = await api('/api/search?q=' + encodeURIComponent(query));
      const items = data.results || [];
      if (items.length === 0) {
        resEl.innerHTML = '<div class="empty-hint">未找到匹配的笔记</div>';
        return;
      }
      resEl.innerHTML = items.map((item) => `
        <div class="search-item" data-open-search="${escapeHTML(item.path)}">
          <div class="search-item-title">${escapeHTML(item.title)}</div>
          <div class="search-item-path">${escapeHTML(item.path)}</div>
          ${(item.snippets || []).map((s) => `<div class="search-item-snip">${escapeHTML(s)}</div>`).join('')}
        </div>
      `).join('');
    } catch (e) {
      resEl.innerHTML = `<div class="empty-hint">${escapeHTML(e.message)}</div>`;
    }
  }

  // ==================== Multi-Tabs Management ====================
  function getActiveTab() {
    return state.tabs.find((t) => t.id === state.activeTabId) || null;
  }

  function makeTabId() {
    return 'tab_' + Date.now().toString(36) + '_' + Math.random().toString(36).slice(2, 6);
  }

  function persistTabsToStorage() {
    if (!state.activeVault) return;
    const key = 'fnos_obs_tabs_' + state.activeVault.id;
    const serializable = {
      activeIdx: Math.max(0, state.tabs.findIndex((t) => t.id === state.activeTabId)),
      items: state.tabs
        .filter((t) => t.path)
        .map((t) => ({ path: t.path, type: t.type })),
    };
    localStorage.setItem(key, JSON.stringify(serializable));
  }

  async function restoreTabsFromStorage() {
    if (!state.activeVault) return;
    const key = 'fnos_obs_tabs_' + state.activeVault.id;
    state.tabs = [];
    state.activeTabId = null;
    try {
      const raw = localStorage.getItem(key);
      if (raw) {
        const parsed = JSON.parse(raw);
        if (parsed && Array.isArray(parsed.items) && parsed.items.length > 0) {
          for (const it of parsed.items.slice(0, 12)) {
            await openFileInTab(it.path, it.type || 'note', { forceNewTab: true, silentError: true });
          }
          if (state.tabs.length > 0) {
            const target = state.tabs[Math.min(parsed.activeIdx || 0, state.tabs.length - 1)];
            activateTab(target.id);
            return;
          }
        }
      }
    } catch (_) {}
    renderWorkspaceView();
  }

  async function openFileInTab(filePath, fileType = 'note', options = {}) {
    const { forceNewTab = false, heading = '', silentError = false } = options;

    // Check if already opened in a tab
    const existing = state.tabs.find((t) => t.path === filePath);
    if (existing) {
      activateTab(existing.id);
      if (heading) scrollToHeading(heading);
      closeMobileDrawers();
      return;
    }

    let tab = getActiveTab();
    const shouldCreateNew = forceNewTab || !tab || (tab.path && tab.content !== tab.savedContent);

    if (fileType === 'image' || IMAGE_EXTS.has(filePath.slice(filePath.lastIndexOf('.')).toLowerCase())) {
      const imgTab = {
        id: shouldCreateNew ? makeTabId() : tab.id,
        type: 'image',
        path: filePath,
        title: filePath.split('/').pop(),
        content: '',
        savedContent: '',
        mode: 'read',
        backlinks: [],
      };
      if (shouldCreateNew) {
        state.tabs.push(imgTab);
      } else {
        const idx = state.tabs.findIndex((t) => t.id === tab.id);
        state.tabs[idx] = imgTab;
      }
      activateTab(imgTab.id);
      persistTabsToStorage();
      closeMobileDrawers();
      return;
    }

    try {
      const data = await api('/api/note?path=' + encodeURIComponent(filePath));
      const noteTab = {
        id: shouldCreateNew ? makeTabId() : tab.id,
        type: 'note',
        path: data.path,
        title: data.title,
        content: data.content,
        savedContent: data.content,
        mode: 'read',
        backlinks: data.backlinks || [],
      };
      if (shouldCreateNew) {
        state.tabs.push(noteTab);
      } else {
        const idx = state.tabs.findIndex((t) => t.id === tab.id);
        state.tabs[idx] = noteTab;
      }
      activateTab(noteTab.id);
      if (heading) {
        setTimeout(() => scrollToHeading(heading), 40);
      }
      persistTabsToStorage();
      closeMobileDrawers();
    } catch (e) {
      if (!silentError) showToast(e.message);
    }
  }

  function createBlankTab() {
    const blank = {
      id: makeTabId(),
      type: 'empty',
      path: '',
      title: '新标签页',
      content: '',
      savedContent: '',
      mode: 'read',
      backlinks: [],
    };
    state.tabs.push(blank);
    activateTab(blank.id);
  }

  function closeTab(tabId, ev) {
    if (ev) ev.stopPropagation();
    const idx = state.tabs.findIndex((t) => t.id === tabId);
    if (idx < 0) return;
    const t = state.tabs[idx];
    if (t.type === 'note' && t.content !== t.savedContent) {
      if (!confirm(`「${t.title}」有尚未保存的修改，确定关闭吗？`)) {
        return;
      }
    }
    state.tabs.splice(idx, 1);
    if (state.activeTabId === tabId) {
      const next = state.tabs[idx] || state.tabs[idx - 1] || null;
      state.activeTabId = next ? next.id : null;
    }
    persistTabsToStorage();
    renderWorkspaceView();
  }

  function activateTab(tabId) {
    state.activeTabId = tabId;
    persistTabsToStorage();
    renderWorkspaceView();
  }

  function renderTabsBar() {
    const bar = $('#tabs-bar');
    bar.innerHTML = state.tabs.map((t) => {
      const isAct = t.id === state.activeTabId;
      const isDirty = t.type === 'note' && t.content !== t.savedContent;
      return `
        <div class="tab-item ${isAct ? 'active' : ''}" data-tab-id="${t.id}" title="${escapeHTML(t.path || t.title)}">
          ${isDirty ? '<span class="tab-dirty">●</span>' : ''}
          <span class="tab-title">${escapeHTML(t.title || '新标签页')}</span>
          <span class="tab-close" data-close-tab="${t.id}">✕</span>
        </div>`;
    }).join('');
  }

  // ==================== Workspace View & Markdown Rendering ====================
  function renderWorkspaceView() {
    renderTabsBar();
    renderFileTree();

    const tab = getActiveTab();
    const emptyEl = $('#empty-state');
    const noteContainer = $('#editor-read-container');
    const imgContainer = $('#image-tab-container');
    const toolbar = $('#note-toolbar');
    const fmtBar = $('#editor-format-bar');

    if (!tab || tab.type === 'empty') {
      emptyEl.classList.remove('hidden');
      noteContainer.classList.add('hidden');
      imgContainer.classList.add('hidden');
      toolbar.classList.add('hidden');
      fmtBar.classList.add('hidden');
      $('#outline-list').innerHTML = '<div class="empty-hint">未打开笔记</div>';
      $('#backlinks-count').textContent = '0';
      $('#backlinks-list').innerHTML = '<div class="empty-hint">未打开笔记</div>';
      return;
    }

    emptyEl.classList.add('hidden');

    if (tab.type === 'image') {
      noteContainer.classList.add('hidden');
      toolbar.classList.add('hidden');
      fmtBar.classList.add('hidden');
      imgContainer.classList.remove('hidden');
      const src = `${API_BASE}/api/attachment?target=${encodeURIComponent(tab.path)}`;
      $('#image-tab-img').src = src;
      $('#image-tab-caption').textContent = tab.path;
      return;
    }

    // Note Tab
    imgContainer.classList.add('hidden');
    toolbar.classList.remove('hidden');
    noteContainer.classList.remove('hidden');
    noteContainer.setAttribute('data-view', tab.mode);

    $('#note-breadcrumb').textContent = tab.path;
    $$('.mode-btn').forEach((b) => {
      b.classList.toggle('active', b.dataset.mode === tab.mode);
    });

    const isEditing = tab.mode === 'edit' || tab.mode === 'split';
    const isDirty = tab.content !== tab.savedContent;
    $('#btn-save-note').classList.toggle('hidden', !(isEditing || isDirty));
    $('#btn-save-note').textContent = isDirty ? '保存 *' : '已保存';
    $('#btn-upload-img-label').classList.toggle('hidden', !isEditing);
    fmtBar.classList.toggle('hidden', !isEditing);

    const ed = ensureCMEditor();
    if (ed) {
      ed.setLivePreview(tab.mode === 'edit');
      if (ed.getValue() !== tab.content) {
        ed.setValue(tab.content);
      }
    }

    renderPreviewAndOutline(tab);
    renderBacklinks(tab.backlinks || []);
  }

  function renderPreviewAndOutline(tab) {
    const { html, headings } = renderObsidianMarkdown(tab.content, tab.path);
    $('#markdown-preview').innerHTML = html;

    const outEl = $('#outline-list');
    if (headings.length === 0) {
      outEl.innerHTML = '<div class="empty-hint">当前文档无标题</div>';
    } else {
      outEl.innerHTML = headings.map((h) => `
        <div class="outline-item" style="padding-left:${(h.level - 1) * 10 + 8}px" data-goto-anchor="${escapeHTML(h.id)}">
          ${escapeHTML(h.text)}
        </div>
      `).join('');
    }
  }

  function renderBacklinks(backlinks) {
    $('#backlinks-count').textContent = String(backlinks.length);
    const el = $('#backlinks-list');
    if (backlinks.length === 0) {
      el.innerHTML = '<div class="empty-hint">暂无其他笔记链接到此篇</div>';
      return;
    }
    el.innerHTML = backlinks.map((b) => `
      <div class="backlink-card" data-open-backlink="${escapeHTML(b.sourcePath)}">
        <div class="backlink-title">📄 ${escapeHTML(b.sourceTitle)}</div>
        <div class="backlink-snip">${escapeHTML(b.snippet)}</div>
      </div>
    `).join('');
  }

  function scrollToHeading(headingText) {
    const slug = slugifyHeading(headingText);
    const pane = $('#preview-scroll-pane');
    const target = document.getElementById('h-' + slug) ||
      Array.from(pane.querySelectorAll('h1,h2,h3,h4,h5,h6')).find((el) =>
        el.textContent.trim().toLowerCase() === headingText.trim().toLowerCase()
      );
    if (target) {
      target.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }
  }

  // ==================== Obsidian Markdown Parser ====================
  function highlightCode(code, lang) {
    let escaped = escapeHTML(code);
    if (!lang) return escaped;
    // Lightweight token highlighter safe on HTML-escaped string
    escaped = escaped.replace(
      /\b(func|package|import|return|if|else|for|range|var|const|type|struct|def|class|async|await|function|let|try|catch|from|select|where|insert|update|delete|true|false|null|nil)\b/g,
      '<span style="color:#c792ea">$1</span>'
    );
    return escaped;
  }

  function renderObsidianMarkdown(rawMd, currentNotePath) {
    const text = String(rawMd || '').replace(/\r\n/g, '\n');
    let lines = text.split('\n');
    let frontmatterHTML = '';

    // 1. YAML Frontmatter
    if (lines[0] && lines[0].trim() === '---') {
      let endIdx = -1;
      for (let i = 1; i < Math.min(lines.length, 60); i++) {
        if (lines[i].trim() === '---' || lines[i].trim() === '...') {
          endIdx = i;
          break;
        }
      }
      if (endIdx > 0) {
        const fmLines = lines.slice(1, endIdx);
        const rows = [];
        const cleanTag = (raw) => String(raw || '').trim().replace(/^["']|["']$/g, '').replace(/^#/, '').trim();
        const renderTagChips = (tags) =>
          `<div class="frontmatter-tags">${tags.map((t) => `<span class="inline-tag" data-tag="${escapeHTML(t)}">#${escapeHTML(t)}</span>`).join('')}</div>`;
        for (let fi = 0; fi < fmLines.length; fi++) {
          const fmLine = fmLines[fi];
          const m = fmLine.match(/^([^:#]+):\s*(.*)$/);
          if (!m) continue;
          const key = m[1].trim();
          const val = m[2].trim();
          const keyLower = key.toLowerCase();
          if (keyLower === 'tags' || keyLower === 'tag') {
            let parsedTags = [];
            if (!val) {
              while (fi + 1 < fmLines.length && /^\s*-\s+/.test(fmLines[fi + 1])) {
                fi++;
                const item = cleanTag(fmLines[fi].replace(/^\s*-\s+/, ''));
                if (item) parsedTags.push(item);
              }
            } else if (val.startsWith('[') && val.endsWith(']')) {
              parsedTags = val.slice(1, -1).split(',').map(cleanTag).filter(Boolean);
            } else if (val.includes(',')) {
              parsedTags = val.split(',').map(cleanTag).filter(Boolean);
            } else {
              parsedTags = val.split(/\s+/).map(cleanTag).filter(Boolean);
            }
            if (parsedTags.length > 0) {
              rows.push(`<div class="frontmatter-row"><span class="frontmatter-key">${escapeHTML(key)}</span>${renderTagChips(parsedTags)}</div>`);
              continue;
            }
          }
          rows.push(`<div class="frontmatter-row"><span class="frontmatter-key">${escapeHTML(key)}</span><span>${escapeHTML(val)}</span></div>`);
        }
        const rowsHTML = rows.join('');
        if (rowsHTML) {
          frontmatterHTML = `<div class="frontmatter-card"><div class="frontmatter-title">笔记属性 (Properties)</div>${rowsHTML}</div>`;
        }
        lines = lines.slice(endIdx + 1);
      }
    }

    const headings = [];
    const htmlBlocks = [];
    let i = 0;

    function parseInline(str) {
      const codeSpans = [];
      // Protect inline code `...`
      let s = str.replace(/`([^`\n]+)`/g, (_, code) => {
        const idx = codeSpans.push(`<code>${escapeHTML(code)}</code>`) - 1;
        return `\x00CODE${idx}\x00`;
      });

      s = escapeHTML(s);

      // Obsidian Embeds: ![[target|size]]
      s = s.replace(/!\[\[([^\[\]\n]+)\]\]/g, (_, inner) => {
        const parts = inner.split('|');
        const rawTarget = parts[0].trim();
        const sizeSpec = (parts[1] || '').trim();
        const dotIdx = rawTarget.lastIndexOf('.');
        const ext = dotIdx >= 0 ? rawTarget.slice(dotIdx).toLowerCase() : '';

        if (ext && IMAGE_EXTS.has(ext)) {
          let widthAttr = '';
          const wm = sizeSpec.match(/^(\d+)(?:x\d+)?$/);
          if (wm) widthAttr = ` style="max-width:${wm[1]}px"`;
          const url = `${API_BASE}/api/attachment?target=${encodeURIComponent(rawTarget)}&from=${encodeURIComponent(currentNotePath || '')}`;
          return `<img class="md-image" src="${url}" alt="${rawTarget}"${widthAttr} loading="lazy" />`;
        }
        // Embedded note or non-image attachment link
        if (!ext || ext === '.md') {
          return `<a class="wikilink" data-wikilink="${rawTarget}">📄 ${sizeSpec || rawTarget}</a>`;
        }
        const fileUrl = `${API_BASE}/api/attachment?target=${encodeURIComponent(rawTarget)}&from=${encodeURIComponent(currentNotePath || '')}`;
        return `<a href="${fileUrl}" target="_blank" rel="noopener">📎 ${rawTarget}</a>`;
      });

      // Obsidian WikiLinks: [[target#heading|alias]]
      s = s.replace(/\[\[([^\[\]\n]+)\]\]/g, (_, inner) => {
        const pipeIdx = inner.indexOf('|');
        const targetAndHash = pipeIdx >= 0 ? inner.slice(0, pipeIdx).trim() : inner.trim();
        const alias = pipeIdx >= 0 ? inner.slice(pipeIdx + 1).trim() : '';
        const display = alias || targetAndHash.replace(/\.md$/i, '');
        return `<a class="wikilink" data-wikilink="${targetAndHash}">${display}</a>`;
      });

      // Standard Markdown Images: ![alt](url)
      s = s.replace(/!\[([^\]]*)\]\(([^)]+)\)/g, (_, alt, rawUrl) => {
        const cleanUrl = rawUrl.trim().replace(/^&lt;|&gt;$/g, '');
        let finalSrc = cleanUrl;
        if (!/^(https?:|data:|blob:)/i.test(cleanUrl)) {
          finalSrc = `${API_BASE}/api/attachment?target=${encodeURIComponent(cleanUrl)}&from=${encodeURIComponent(currentNotePath || '')}`;
        }
        let widthAttr = '';
        const wm = alt.match(/\|(\d+)$/);
        if (wm) widthAttr = ` style="max-width:${wm[1]}px"`;
        return `<img class="md-image" src="${finalSrc}" alt="${alt}"${widthAttr} loading="lazy" />`;
      });

      // Standard Markdown Links: [text](url)
      s = s.replace(/\[([^\]]+)\]\(([^)]+)\)/g, (_, label, rawUrl) => {
        const cleanUrl = rawUrl.trim();
        if (/^javascript:/i.test(cleanUrl)) return label;
        if (!/^(https?:|mailto:|#)/i.test(cleanUrl) && cleanUrl.toLowerCase().endsWith('.md')) {
          return `<a class="wikilink" data-wikilink="${cleanUrl}">${label}</a>`;
        }
        return `<a href="${cleanUrl}" target="_blank" rel="noopener">${label}</a>`;
      });

      // Bold, Italic, Strikethrough, Obsidian Highlight ==text==
      s = s.replace(/==([^=\n]+)==/g, '<mark>$1</mark>');
      s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
      s = s.replace(/~~([^~]+)~~/g, '<del>$1</del>');
      s = s.replace(/(^|[\s(])\*([^*\n]+)\*(?=[\s).,!?:;]|$)/g, '$1<em>$2</em>');

      // Inline #tags
      s = s.replace(/(^|[\s(\[，。；：])#([\p{L}\p{N}_\-/]+)/gu, (full, pre, tag) => {
        if (/^\d+$/.test(tag) || /^[0-9a-fA-F]{3,6}$/.test(tag)) return full;
        return `${pre}<span class="inline-tag" data-tag="${tag}">#${tag}</span>`;
      });

      // Restore inline code spans
      s = s.replace(/\x00CODE(\d+)\x00/g, (_, idx) => codeSpans[Number(idx)] || '');
      return s;
    }

    while (i < lines.length) {
      const line = lines[i];
      const trimmed = line.trim();

      if (!trimmed) {
        i++;
        continue;
      }

      // Fenced Code Block
      const fenceMatch = line.match(/^\s*(`{3,}|~{3,})\s*([^\s`~]*)/);
      if (fenceMatch) {
        const fence = fenceMatch[1];
        const lang = fenceMatch[2] || '';
        const codeLines = [];
        i++;
        while (i < lines.length && !lines[i].trim().startsWith(fence)) {
          codeLines.push(lines[i]);
          i++;
        }
        i++; // skip closing fence
        const rawCode = codeLines.join('\n');
        htmlBlocks.push(`
          <div class="code-block-wrap">
            <div class="code-block-header">
              <span>${escapeHTML(lang || 'text')}</span>
              <button class="copy-code-btn" data-raw-code="${encodeURIComponent(rawCode)}">复制</button>
            </div>
            <pre><code>${highlightCode(rawCode, lang)}</code></pre>
          </div>`);
        continue;
      }

      // Headings
      const hMatch = line.match(/^(#{1,6})\s+(.+)$/);
      if (hMatch) {
        const level = hMatch[1].length;
        const rawTitle = hMatch[2].trim();
        const slug = slugifyHeading(rawTitle) + '-' + headings.length;
        const plainSlug = slugifyHeading(rawTitle);
        headings.push({ level, text: rawTitle.replace(/\[\[|\]\]|\*\*/g, ''), id: 'h-' + slug });
        htmlBlocks.push(`<h${level} id="h-${slug}" data-slug="h-${plainSlug}">${parseInline(rawTitle)}</h${level}>`);
        i++;
        continue;
      }

      // Horizontal Rule
      if (/^(\*{3,}|-{3,}|_{3,})$/.test(trimmed)) {
        htmlBlocks.push('<hr />');
        i++;
        continue;
      }

      // Blockquotes & Obsidian Callouts (> [!NOTE])
      if (/^\s*>\s?/.test(line)) {
        const qLines = [];
        while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
          qLines.push(lines[i].replace(/^\s*>\s?/, ''));
          i++;
        }
        const calloutMatch = qLines[0] && qLines[0].match(/^\[!([a-zA-Z0-9_-]+)\]([+-])?\s*(.*)$/);
        if (calloutMatch) {
          const cType = calloutMatch[1].toLowerCase();
          const foldFlag = calloutMatch[2];
          const cTitle = calloutMatch[3] || calloutMatch[1].toUpperCase();
          const bodyHTML = qLines.slice(1).map((l) => `<p>${parseInline(l)}</p>`).join('');
          if (foldFlag) {
            const openAttr = foldFlag === '+' ? ' open' : '';
            htmlBlocks.push(`<details class="callout callout-${escapeHTML(cType)}"${openAttr}><summary class="callout-title">💡 ${parseInline(cTitle)}</summary>${bodyHTML}</details>`);
          } else {
            htmlBlocks.push(`<div class="callout callout-${escapeHTML(cType)}"><div class="callout-title">💡 ${parseInline(cTitle)}</div>${bodyHTML}</div>`);
          }
        } else {
          htmlBlocks.push(`<blockquote>${qLines.map((l) => parseInline(l)).join('<br/>')}</blockquote>`);
        }
        continue;
      }

      // GFM Table
      if (line.includes('|') && i + 1 < lines.length && /^\s*\|?[\s:-]+\|[\s|:-]*$/.test(lines[i + 1])) {
        const splitCells = (row) =>
          row.trim().replace(/^\||\|$/g, '').split('|').map((c) => parseInline(c.trim()));
        const headers = splitCells(lines[i]);
        i += 2;
        const bodyRows = [];
        while (i < lines.length && lines[i].includes('|') && lines[i].trim() !== '') {
          bodyRows.push(splitCells(lines[i]));
          i++;
        }
        const thHTML = headers.map((h) => `<th>${h}</th>`).join('');
        const tbHTML = bodyRows.map((r) => `<tr>${headers.map((_, idx) => `<td>${r[idx] || ''}</td>`).join('')}</tr>`).join('');
        htmlBlocks.push(`<table><thead><tr>${thHTML}</tr></thead><tbody>${tbHTML}</tbody></table>`);
        continue;
      }

      // Lists (Unordered, Ordered, Task Lists)
      if (/^\s*([-*+]|\d+\.)\s+/.test(line)) {
        const isOrdered = /^\s*\d+\.\s+/.test(line);
        const tag = isOrdered ? 'ol' : 'ul';
        const itemsHTML = [];
        while (i < lines.length && /^\s*([-*+]|\d+\.)\s+/.test(lines[i])) {
          const rawItem = lines[i].replace(/^\s*([-*+]|\d+\.)\s+/, '');
          const taskMatch = rawItem.match(/^\[([ xX])\]\s+(.*)$/);
          if (taskMatch) {
            const checked = taskMatch[1].toLowerCase() === 'x';
            itemsHTML.push(
              `<li class="task-list-item"><input type="checkbox" class="task-checkbox" data-task-text="${escapeHTML(taskMatch[2])}" ${checked ? 'checked' : ''} />${parseInline(taskMatch[2])}</li>`
            );
          } else {
            itemsHTML.push(`<li>${parseInline(rawItem)}</li>`);
          }
          i++;
        }
        htmlBlocks.push(`<${tag}>${itemsHTML.join('')}</${tag}>`);
        continue;
      }

      // Standard Paragraph
      const pLines = [];
      while (
        i < lines.length &&
        lines[i].trim() !== '' &&
        !lines[i].match(/^\s*(`{3,}|~{3,})/) &&
        !lines[i].match(/^#{1,6}\s+/) &&
        !/^\s*>\s?/.test(lines[i]) &&
        !/^\s*([-*+]|\d+\.)\s+/.test(lines[i])
      ) {
        pLines.push(parseInline(lines[i]));
        i++;
      }
      htmlBlocks.push(`<p>${pLines.join('<br/>')}</p>`);
    }

    return {
      html: frontmatterHTML + htmlBlocks.join('\n'),
      headings,
    };
  }

  // ==================== Custom Modals & Context Menu ====================
  let inputModalResolve = null;
  function openInputModal({ title, label, defaultValue = '', submitText = '确定' }) {
    return new Promise((resolve) => {
      if (inputModalResolve) inputModalResolve(null);
      inputModalResolve = resolve;
      $('#input-modal-title').textContent = title;
      $('#input-modal-label').textContent = label;
      $('#input-modal-field').value = defaultValue;
      $('#input-modal-error').classList.add('hidden');
      $('#btn-submit-input-modal').textContent = submitText;
      $('#input-modal').classList.remove('hidden');
      setTimeout(() => {
        const f = $('#input-modal-field');
        f.focus();
        const slashIdx = f.value.lastIndexOf('/');
        const dotIdx = f.value.toLowerCase().endsWith('.md') ? f.value.length - 3 : f.value.length;
        if (slashIdx >= 0 && dotIdx > slashIdx + 1) {
          f.setSelectionRange(slashIdx + 1, dotIdx);
        } else {
          f.select();
        }
      }, 30);
    });
  }

  function closeInputModal(val) {
    $('#input-modal').classList.add('hidden');
    if (inputModalResolve) {
      const r = inputModalResolve;
      inputModalResolve = null;
      r(val);
    }
  }

  let confirmModalResolve = null;
  function openConfirmModal({ title, message, target = '', confirmText = '确认删除' }) {
    return new Promise((resolve) => {
      if (confirmModalResolve) confirmModalResolve(false);
      confirmModalResolve = resolve;
      $('#confirm-modal-title').textContent = title;
      $('#confirm-modal-message').textContent = message;
      const tEl = $('#confirm-modal-target');
      if (target) {
        tEl.textContent = target;
        tEl.classList.remove('hidden');
      } else {
        tEl.classList.add('hidden');
      }
      $('#btn-ok-confirm-modal').textContent = confirmText;
      $('#confirm-modal').classList.remove('hidden');
      setTimeout(() => $('#btn-cancel-confirm-modal').focus(), 30);
    });
  }

  function closeConfirmModal(ok) {
    $('#confirm-modal').classList.add('hidden');
    if (confirmModalResolve) {
      const r = confirmModalResolve;
      confirmModalResolve = null;
      r(Boolean(ok));
    }
  }

  function closeContextMenu() {
    const menu = $('#context-menu');
    if (menu) menu.classList.add('hidden');
  }

  function openContextMenu(x, y, items) {
    const menu = $('#context-menu');
    menu.innerHTML = '';
    for (const item of items) {
      if (item.separator) {
        const sep = document.createElement('div');
        sep.className = 'context-menu-sep';
        menu.appendChild(sep);
        continue;
      }
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'context-menu-item' + (item.danger ? ' danger' : '');
      btn.textContent = item.label;
      btn.addEventListener('click', (ev) => {
        ev.stopPropagation();
        closeContextMenu();
        item.action();
      });
      menu.appendChild(btn);
    }
    menu.classList.remove('hidden');
    const rect = menu.getBoundingClientRect();
    const maxX = Math.max(8, window.innerWidth - rect.width - 8);
    const maxY = Math.max(8, window.innerHeight - rect.height - 8);
    menu.style.left = Math.min(Math.max(8, x), maxX) + 'px';
    menu.style.top = Math.min(Math.max(8, y), maxY) + 'px';
  }

  async function copyTextToClipboard(text) {
    try {
      await navigator.clipboard.writeText(text);
      showToast('已复制到剪贴板');
    } catch (_) {
      showToast('复制失败，请手动复制');
    }
  }

  // ==================== Obsidian Appearance Compatibility ====================
  function appearanceStorageKey() {
    return state.activeVault ? 'fnos_obs_appearance_' + state.activeVault.id : '';
  }

  function ensureStyleTag(id) {
    let el = document.getElementById(id);
    if (!el) {
      el = document.createElement('style');
      el.id = id;
      document.head.appendChild(el);
    }
    return el;
  }

  function saveAppearancePrefs() {
    const key = appearanceStorageKey();
    if (!key || !state.appearancePrefs) return;
    try {
      localStorage.setItem(key, JSON.stringify(state.appearancePrefs));
    } catch (_) {}
  }

  function defaultAppearancePrefs(info) {
    return {
      enabled: Boolean(info && info.hasObsidian && (info.cssTheme || (info.enabledSnippets && info.enabledSnippets.length) || info.accentColor || info.baseFontSize)),
      theme: (info && info.cssTheme && (info.availableThemes || []).includes(info.cssTheme)) ? info.cssTheme : '',
      snippets: (info && Array.isArray(info.enabledSnippets))
        ? info.enabledSnippets.filter((s) => (info.availableSnippets || []).includes(s))
        : [],
      fontSize: (info && info.baseFontSize) ? info.baseFontSize : 0,
    };
  }

  async function loadVaultAppearance() {
    if (!state.activeVault) {
      state.appearanceInfo = null;
      state.appearancePrefs = null;
      await applyVaultAppearance();
      return;
    }
    try {
      const info = await api('/api/appearance');
      state.appearanceInfo = info;
      const key = appearanceStorageKey();
      let saved = null;
      if (key) {
        try {
          const raw = localStorage.getItem(key);
          if (raw) saved = JSON.parse(raw);
        } catch (_) {}
      }
      if (saved && typeof saved === 'object') {
        state.appearancePrefs = {
          enabled: Boolean(saved.enabled),
          theme: typeof saved.theme === 'string' && (info.availableThemes || []).includes(saved.theme) ? saved.theme : '',
          snippets: Array.isArray(saved.snippets)
            ? saved.snippets.filter((s) => (info.availableSnippets || []).includes(s))
            : [],
          fontSize: Number(saved.fontSize) || 0,
        };
      } else {
        state.appearancePrefs = defaultAppearancePrefs(info);
      }
    } catch (_) {
      state.appearanceInfo = null;
      state.appearancePrefs = null;
    }
    await applyVaultAppearance();
  }

  async function applyVaultAppearance() {
    const varsEl = ensureStyleTag('obsidian-vars-style');
    const themeEl = ensureStyleTag('obsidian-theme-style');
    const snipEl = ensureStyleTag('obsidian-snippets-style');
    const info = state.appearanceInfo;
    const prefs = state.appearancePrefs;

    // Add Obsidian class hook for markdown preview compatibility
    const previewEl = $('#markdown-preview');
    if (previewEl) previewEl.classList.add('markdown-preview-view');

    if (!info || !prefs || !prefs.enabled) {
      varsEl.textContent = '';
      themeEl.textContent = '';
      snipEl.textContent = '';
      return;
    }

    const varLines = [];
    if (info.accentColor && /^#[0-9a-fA-F]{3,8}$/.test(info.accentColor)) {
      varLines.push(`--accent: ${info.accentColor};`);
      varLines.push(`--color-accent: ${info.accentColor};`);
      varLines.push(`--interactive-accent: ${info.accentColor};`);
      varLines.push(`--link-color: ${info.accentColor};`);
      varLines.push(`--text-accent: ${info.accentColor};`);
    }
    if (prefs.fontSize >= 12 && prefs.fontSize <= 24) {
      varLines.push(`--font-text-size: ${prefs.fontSize}px;`);
      varLines.push(`--reader-font-size: ${prefs.fontSize}px;`);
    }
    varsEl.textContent = varLines.length ? `:root {\n  ${varLines.join('\n  ')}\n}` : '';

    if (prefs.theme) {
      try {
        const resp = await fetch(`${API_BASE}/api/appearance/css?kind=theme&name=${encodeURIComponent(prefs.theme)}`, {
          credentials: 'same-origin',
        });
        themeEl.textContent = resp.ok ? await resp.text() : '';
      } catch (_) {
        themeEl.textContent = '';
      }
    } else {
      themeEl.textContent = '';
    }

    const cssParts = [];
    for (const sn of prefs.snippets || []) {
      try {
        const resp = await fetch(`${API_BASE}/api/appearance/css?kind=snippet&name=${encodeURIComponent(sn)}`, {
          credentials: 'same-origin',
        });
        if (resp.ok) {
          cssParts.push(`/* snippet: ${sn} */\n` + (await resp.text()));
        }
      } catch (_) {}
    }
    snipEl.textContent = cssParts.join('\n\n');
  }

  async function openAppearanceModal() {
    if (!state.activeVault) {
      openVaultModal();
      return;
    }
    if (!state.appearanceInfo) {
      await loadVaultAppearance();
    }
    const info = state.appearanceInfo || { hasObsidian: false, availableThemes: [], availableSnippets: [] };
    if (!state.appearancePrefs) {
      state.appearancePrefs = defaultAppearancePrefs(info);
    }
    const prefs = state.appearancePrefs;

    const statusEl = $('#appearance-status');
    if (!info.hasObsidian) {
      statusEl.textContent = '当前 Vault 未检测到 .obsidian 目录，仅可调节基础阅读字号。';
    } else {
      statusEl.textContent = `检测到 ${info.availableThemes.length} 个主题、${info.availableSnippets.length} 个 CSS 片段` +
        (info.cssTheme ? `（Obsidian 当前主题：${info.cssTheme}）` : '') + '。';
    }

    $('#app-enable-obsidian').checked = Boolean(prefs.enabled);

    const sel = $('#app-theme-select');
    sel.innerHTML = '<option value="">不使用外部主题</option>' +
      (info.availableThemes || []).map((t) => `<option value="${escapeHTML(t)}">${escapeHTML(t)}</option>`).join('');
    sel.value = prefs.theme || '';

    const snipBox = $('#app-snippets-list');
    const allSnips = info.availableSnippets || [];
    if (allSnips.length === 0) {
      snipBox.innerHTML = '<div class="empty-hint">未在 .obsidian/snippets/ 下找到 CSS 片段</div>';
    } else {
      const enabledSet = new Set(prefs.snippets || []);
      snipBox.innerHTML = allSnips.map((s) => `
        <label class="snippet-item">
          <input type="checkbox" data-snippet-name="${escapeHTML(s)}" ${enabledSet.has(s) ? 'checked' : ''} />
          <span>${escapeHTML(s)}.css</span>
        </label>
      `).join('');
    }

    const slider = $('#app-font-size');
    const fsVal = prefs.fontSize >= 12 && prefs.fontSize <= 24 ? prefs.fontSize : 15;
    slider.value = String(fsVal);
    $('#app-font-size-val').textContent = prefs.fontSize ? `${prefs.fontSize}px` : '默认 (15px)';

    $('#appearance-modal').classList.remove('hidden');
  }

  // ==================== Note CRUD & Image Paste Upload ====================
  async function saveActiveNote() {
    const tab = getActiveTab();
    if (!tab || tab.type !== 'note') return;
    try {
      await api('/api/note', {
        method: 'PUT',
        json: { path: tab.path, content: tab.content },
      });
      tab.savedContent = tab.content;
      showToast('已保存');
      renderWorkspaceView();
      await loadVaultTree(false);
    } catch (e) {
      showToast(e.message);
    }
  }

  async function promptCreateItem(itemType, parentDir = null) {
    if (!state.activeVault) {
      openVaultModal();
      return;
    }
    let defaultPrefix = '';
    if (parentDir !== null) {
      defaultPrefix = parentDir ? (parentDir.endsWith('/') ? parentDir : parentDir + '/') : '';
    } else {
      const activeTab = getActiveTab();
      if (activeTab && activeTab.path && activeTab.path.includes('/')) {
        defaultPrefix = activeTab.path.slice(0, activeTab.path.lastIndexOf('/') + 1);
      }
    }
    const title = itemType === 'folder' ? '新建目录' : '新建笔记';
    const label = itemType === 'folder'
      ? '输入目录名称或相对路径（如：工作记录/2026）：'
      : '输入笔记名称或相对路径（如：会议纪要）：';
    const input = await openInputModal({
      title,
      label,
      defaultValue: defaultPrefix + (itemType === 'folder' ? '新建文件夹' : '未命名笔记'),
      submitText: '创建',
    });
    if (!input || !input.trim()) return;

    try {
      const cleanInput = input.trim();
      const initialContent = itemType === 'note' ? `# ${cleanInput.split('/').pop().replace(/\.md$/i, '')}\n\n` : '';
      const res = await api('/api/note', {
        method: 'POST',
        json: { path: cleanInput, type: itemType, content: initialContent },
      });
      expandAncestors(res.path);
      if (itemType === 'folder') {
        state.expandedFolders.add(res.path);
        saveExpandedFolders();
      }
      await loadVaultTree(false);
      if (itemType === 'note') {
        await openFileInTab(res.path, 'note', { forceNewTab: true });
        const t = getActiveTab();
        if (t) {
          t.mode = 'edit';
          renderWorkspaceView();
          const ed = ensureCMEditor();
          if (ed) ed.focus();
        }
      } else {
        showToast('目录已创建');
      }
    } catch (e) {
      showToast(e.message);
    }
  }

  async function renameItem(oldPath, isFolder = false) {
    if (!oldPath) return;
    const next = await openInputModal({
      title: isFolder ? '重命名目录' : '重命名 / 移动笔记',
      label: isFolder ? '输入新的目录名称或路径：' : '输入新的笔记名称或路径：',
      defaultValue: oldPath,
      submitText: '保存',
    });
    if (!next || !next.trim() || next.trim() === oldPath) return;
    try {
      const res = await api('/api/note/rename', {
        method: 'POST',
        json: { oldPath, newPath: next.trim() },
      });
      const newPath = res.newPath;

      // Update open tabs affected by rename
      for (const t of state.tabs) {
        if (t.path === oldPath) {
          t.path = newPath;
          t.title = t.type === 'note' ? newPath.split('/').pop().replace(/\.md$/i, '') : newPath.split('/').pop();
        } else if (isFolder && t.path && t.path.startsWith(oldPath + '/')) {
          t.path = newPath + t.path.slice(oldPath.length);
        }
      }

      // Update expanded folder paths
      if (isFolder) {
        const updatedExpanded = new Set();
        for (const p of state.expandedFolders) {
          if (p === oldPath) {
            updatedExpanded.add(newPath);
          } else if (p.startsWith(oldPath + '/')) {
            updatedExpanded.add(newPath + p.slice(oldPath.length));
          } else {
            updatedExpanded.add(p);
          }
        }
        state.expandedFolders = updatedExpanded;
        saveExpandedFolders();
      }

      persistTabsToStorage();
      await loadVaultTree(false);
      renderWorkspaceView();
      showToast('已重命名');
    } catch (e) {
      showToast(e.message);
    }
  }

  async function deleteItem(targetPath, isFolder = false) {
    if (!targetPath) return;
    const ok = await openConfirmModal({
      title: isFolder ? '删除目录' : '删除笔记',
      message: isFolder
        ? '确定要永久删除此目录及其中的全部文件吗？此操作会同步到飞牛文件夹，无法撤销。'
        : '确定要永久删除此文件吗？此操作会同步到飞牛文件夹，无法撤销。',
      target: targetPath,
      confirmText: '确认删除',
    });
    if (!ok) return;
    try {
      await api('/api/note?path=' + encodeURIComponent(targetPath), { method: 'DELETE' });

      // Remove affected tabs silently
      const affected = state.tabs.filter((t) =>
        t.path === targetPath || (isFolder && t.path && t.path.startsWith(targetPath + '/'))
      );
      if (affected.length > 0) {
        const affectedIds = new Set(affected.map((t) => t.id));
        state.tabs = state.tabs.filter((t) => !affectedIds.has(t.id));
        if (affectedIds.has(state.activeTabId)) {
          state.activeTabId = state.tabs[0] ? state.tabs[0].id : null;
        }
        persistTabsToStorage();
      }

      if (isFolder) {
        const updatedExpanded = new Set();
        for (const p of state.expandedFolders) {
          if (p !== targetPath && !p.startsWith(targetPath + '/')) {
            updatedExpanded.add(p);
          }
        }
        state.expandedFolders = updatedExpanded;
        saveExpandedFolders();
      }

      await loadVaultTree(false);
      renderWorkspaceView();
      showToast('已删除');
    } catch (e) {
      showToast(e.message);
    }
  }

  async function uploadAndInsertImage(file) {
    const tab = getActiveTab();
    if (!tab || tab.type !== 'note') return;
    const fd = new FormData();
    fd.append('file', file);
    fd.append('notePath', tab.path);
    showToast('正在上传图片附件...');
    try {
      const res = await api('/api/upload', {
        method: 'POST',
        body: fd,
      });
      insertAtEditorCursor(res.markdown + '\n');
      showToast('图片已插入：' + res.path);
      await loadVaultTree(false);
    } catch (e) {
      showToast(e.message);
    }
  }

  function insertAtEditorCursor(snippet, wrapAfter = '') {
    const ed = ensureCMEditor();
    const tab = getActiveTab();
    if (!ed || !tab) return;
    ed.insertSnippet(snippet, wrapAfter);
  }

  // ==================== Mobile Drawers ====================
  function closeMobileDrawers() {
    $('#left-sidebar').classList.remove('mobile-open');
    $('#right-sidebar').classList.remove('mobile-open');
    $('#drawer-backdrop').classList.add('hidden');
  }

  // ==================== Event Bindings ====================
  function bindEvents() {
    // Auth submit
    $('#auth-form').addEventListener('submit', async (ev) => {
      ev.preventDefault();
      const password = $('#auth-password').value;
      const remember = $('#auth-remember').checked;
      const errEl = $('#auth-error');
      errEl.classList.add('hidden');
      try {
        const endpoint = state.hasPassword ? '/api/auth/login' : '/api/auth/setup';
        await api(endpoint, { method: 'POST', json: { password, remember } });
        await enterWorkspace();
      } catch (e) {
        errEl.textContent = e.message;
        errEl.classList.remove('hidden');
      }
    });

    // Ribbon & Mobile actions
    $('#btn-toggle-left').addEventListener('click', () => {
      if (window.innerWidth <= 860) {
        const open = !$('#left-sidebar').classList.contains('mobile-open');
        closeMobileDrawers();
        if (open) {
          $('#left-sidebar').classList.add('mobile-open');
          $('#drawer-backdrop').classList.remove('hidden');
        }
      } else {
        $('#left-sidebar').classList.toggle('collapsed');
      }
    });

    $('#btn-mobile-left').addEventListener('click', () => {
      closeMobileDrawers();
      $('#left-sidebar').classList.add('mobile-open');
      $('#drawer-backdrop').classList.remove('hidden');
    });

    $('#btn-mobile-right').addEventListener('click', () => {
      closeMobileDrawers();
      $('#right-sidebar').classList.add('mobile-open');
      $('#drawer-backdrop').classList.remove('hidden');
    });

    $('#drawer-backdrop').addEventListener('click', closeMobileDrawers);

    $('#btn-toggle-right').addEventListener('click', () => {
      $('#right-sidebar').classList.toggle('collapsed');
    });

    $('#btn-quick-search').addEventListener('click', () => {
      $('#left-sidebar').classList.remove('collapsed');
      if (window.innerWidth <= 860) {
        $('#left-sidebar').classList.add('mobile-open');
        $('#drawer-backdrop').classList.remove('hidden');
      }
      switchSidebarTab('search');
      $('#global-search-input').focus();
    });

    $('#btn-new-note-ribbon').addEventListener('click', () => promptCreateItem('note'));
    $('#btn-new-note').addEventListener('click', () => promptCreateItem('note'));
    $('#btn-empty-new').addEventListener('click', () => promptCreateItem('note'));
    $('#btn-new-folder').addEventListener('click', () => promptCreateItem('folder'));
    $('#btn-toggle-expand-all').addEventListener('click', toggleExpandAllFolders);
    $('#btn-refresh-tree').addEventListener('click', () => loadVaultTree(false));
    $('#btn-appearance').addEventListener('click', openAppearanceModal);

    $('#btn-open-vaults').addEventListener('click', openVaultModal);
    $('#sidebar-vault-trigger').addEventListener('click', toggleVaultSwitcherMenu);
    $('#vault-switcher-menu').addEventListener('click', (ev) => {
      const qBtn = ev.target.closest('[data-quick-vault]');
      if (qBtn) {
        switchToVault(qBtn.dataset.quickVault);
        return;
      }
      if (ev.target.closest('#btn-manage-vaults-menu')) {
        closeVaultSwitcherMenu();
        openVaultModal();
      }
    });
    window.addEventListener('click', (ev) => {
      if (!ev.target.closest('.vault-switcher-wrap')) closeVaultSwitcherMenu();
    });
    $('#btn-empty-vault').addEventListener('click', openVaultModal);
    $('#btn-close-vault-modal').addEventListener('click', () => $('#vault-modal').classList.add('hidden'));

    $('#btn-toggle-theme').addEventListener('click', () => {
      applyTheme(state.theme === 'dark' ? 'light' : 'dark');
    });

    $('#btn-lock-app').addEventListener('click', async () => {
      await api('/api/auth/logout', { method: 'POST' });
      showAuthScreen(true);
    });

    // Password modal
    $('#btn-change-pwd').addEventListener('click', () => {
      $('#pwd-old').value = '';
      $('#pwd-new').value = '';
      $('#pwd-error').classList.add('hidden');
      $('#pwd-modal').classList.remove('hidden');
    });
    $('#btn-close-pwd-modal').addEventListener('click', () => $('#pwd-modal').classList.add('hidden'));
    $('#btn-cancel-pwd').addEventListener('click', () => $('#pwd-modal').classList.add('hidden'));
    $('#pwd-form').addEventListener('submit', async (ev) => {
      ev.preventDefault();
      try {
        await api('/api/auth/password', {
          method: 'POST',
          json: {
            oldPassword: $('#pwd-old').value,
            newPassword: $('#pwd-new').value,
          },
        });
        $('#pwd-modal').classList.add('hidden');
        showToast('访问密码已更新');
      } catch (e) {
        $('#pwd-error').textContent = e.message;
        $('#pwd-error').classList.remove('hidden');
      }
    });

    // Sidebar Tabs
    $$('.side-tab').forEach((btn) => {
      btn.addEventListener('click', () => switchSidebarTab(btn.dataset.panel));
    });

    $('#tree-filter-input').addEventListener('input', (ev) => {
      state.treeFilter = ev.target.value;
      renderFileTree();
    });

    $('#global-search-input').addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter') {
        runGlobalSearch(ev.target.value);
      }
    });

    // File tree click & context menu delegation
    $('#file-tree').addEventListener('click', (ev) => {
      const folderRow = ev.target.closest('[data-folder-path]');
      if (folderRow) {
        const fp = folderRow.dataset.folderPath;
        if (state.expandedFolders.has(fp)) {
          state.expandedFolders.delete(fp);
        } else {
          state.expandedFolders.add(fp);
        }
        saveExpandedFolders();
        renderFileTree();
        return;
      }
      const fileRow = ev.target.closest('[data-file-path]');
      if (fileRow) {
        openFileInTab(fileRow.dataset.filePath, fileRow.dataset.fileType, {
          forceNewTab: ev.ctrlKey || ev.metaKey,
        });
      }
    });

    $('#file-tree').addEventListener('contextmenu', (ev) => {
      if (!state.activeVault) return;
      ev.preventDefault();
      const fileRow = ev.target.closest('[data-file-path]');
      if (fileRow) {
        const filePath = fileRow.dataset.filePath;
        const fileType = fileRow.dataset.fileType || 'note';
        openContextMenu(ev.clientX, ev.clientY, [
          {
            label: '↗ 在新标签页打开',
            action: () => openFileInTab(filePath, fileType, { forceNewTab: true }),
          },
          { separator: true },
          {
            label: '✏️ 重命名',
            action: () => renameItem(filePath, false),
          },
          {
            label: '📋 复制路径',
            action: () => copyTextToClipboard(filePath),
          },
          { separator: true },
          {
            label: '🗑️ 删除',
            danger: true,
            action: () => deleteItem(filePath, false),
          },
        ]);
        return;
      }

      const folderRow = ev.target.closest('[data-folder-path]');
      if (folderRow) {
        const folderPath = folderRow.dataset.folderPath;
        const isExpanded = state.expandedFolders.has(folderPath);
        openContextMenu(ev.clientX, ev.clientY, [
          {
            label: '＋ 在此新建笔记',
            action: () => promptCreateItem('note', folderPath),
          },
          {
            label: '📁 在此新建目录',
            action: () => promptCreateItem('folder', folderPath),
          },
          {
            label: isExpanded ? '▸ 折叠目录' : '▾ 展开目录',
            action: () => {
              if (state.expandedFolders.has(folderPath)) {
                state.expandedFolders.delete(folderPath);
              } else {
                state.expandedFolders.add(folderPath);
              }
              saveExpandedFolders();
              renderFileTree();
            },
          },
          { separator: true },
          {
            label: '✏️ 重命名',
            action: () => renameItem(folderPath, true),
          },
          {
            label: '📋 复制路径',
            action: () => copyTextToClipboard(folderPath),
          },
          { separator: true },
          {
            label: '🗑️ 删除目录',
            danger: true,
            action: () => deleteItem(folderPath, true),
          },
        ]);
        return;
      }

      // Empty area inside file tree
      const allExpanded = areAllFoldersExpanded();
      openContextMenu(ev.clientX, ev.clientY, [
        {
          label: '＋ 新建笔记',
          action: () => promptCreateItem('note', ''),
        },
        {
          label: '📁 新建目录',
          action: () => promptCreateItem('folder', ''),
        },
        { separator: true },
        {
          label: allExpanded ? '⊟ 全部折叠' : '⊞ 全部展开',
          action: toggleExpandAllFolders,
        },
        {
          label: '↻ 刷新目录',
          action: () => loadVaultTree(false),
        },
      ]);
    });

    $('#file-tree').addEventListener('scroll', closeContextMenu);
    window.addEventListener('click', (ev) => {
      if (!ev.target.closest('#context-menu')) closeContextMenu();
    });
    window.addEventListener('resize', closeContextMenu);

    // Input & Confirm Modals
    $('#input-modal-form').addEventListener('submit', (ev) => {
      ev.preventDefault();
      const val = $('#input-modal-field').value.trim();
      if (!val) {
        $('#input-modal-error').textContent = '名称不能为空';
        $('#input-modal-error').classList.remove('hidden');
        return;
      }
      closeInputModal(val);
    });
    $('#btn-close-input-modal').addEventListener('click', () => closeInputModal(null));
    $('#btn-cancel-input-modal').addEventListener('click', () => closeInputModal(null));

    $('#btn-close-confirm-modal').addEventListener('click', () => closeConfirmModal(false));
    $('#btn-cancel-confirm-modal').addEventListener('click', () => closeConfirmModal(false));
    $('#btn-ok-confirm-modal').addEventListener('click', () => closeConfirmModal(true));

    // Appearance Modal events
    const applyPrefsChange = async () => {
      if (!state.appearancePrefs) return;
      saveAppearancePrefs();
      await applyVaultAppearance();
    };
    $('#app-enable-obsidian').addEventListener('change', (ev) => {
      if (!state.appearancePrefs) return;
      state.appearancePrefs.enabled = ev.target.checked;
      applyPrefsChange();
    });
    $('#app-theme-select').addEventListener('change', (ev) => {
      if (!state.appearancePrefs) return;
      state.appearancePrefs.theme = ev.target.value;
      applyPrefsChange();
    });
    $('#app-snippets-list').addEventListener('change', (ev) => {
      const cb = ev.target.closest('[data-snippet-name]');
      if (!cb || !state.appearancePrefs) return;
      const name = cb.dataset.snippetName;
      const set = new Set(state.appearancePrefs.snippets || []);
      if (cb.checked) set.add(name);
      else set.delete(name);
      state.appearancePrefs.snippets = Array.from(set);
      applyPrefsChange();
    });
    $('#app-font-size').addEventListener('input', (ev) => {
      const val = Number(ev.target.value) || 15;
      $('#app-font-size-val').textContent = `${val}px`;
      if (!state.appearancePrefs) return;
      state.appearancePrefs.fontSize = val;
      applyPrefsChange();
    });
    $('#btn-reset-appearance').addEventListener('click', () => {
      state.appearancePrefs = { enabled: false, theme: '', snippets: [], fontSize: 0 };
      saveAppearancePrefs();
      applyVaultAppearance();
      $('#app-enable-obsidian').checked = false;
      $('#app-theme-select').value = '';
      $$('#app-snippets-list input[type="checkbox"]').forEach((c) => { c.checked = false; });
      $('#app-font-size').value = '15';
      $('#app-font-size-val').textContent = '默认 (15px)';
      showToast('已恢复默认样式');
    });
    $('#btn-close-appearance-modal').addEventListener('click', () => $('#appearance-modal').classList.add('hidden'));
    $('#btn-done-appearance').addEventListener('click', () => $('#appearance-modal').classList.add('hidden'));

    $('#file-tree').addEventListener('auxclick', (ev) => {
      if (ev.button === 1) {
        const fileRow = ev.target.closest('[data-file-path]');
        if (fileRow) {
          ev.preventDefault();
          openFileInTab(fileRow.dataset.filePath, fileRow.dataset.fileType, { forceNewTab: true });
        }
      }
    });

    // Search & Tag clicks
    $('#search-results').addEventListener('click', (ev) => {
      const card = ev.target.closest('[data-open-search]');
      if (card) {
        openFileInTab(card.dataset.openSearch, 'note', { forceNewTab: ev.ctrlKey || ev.metaKey });
      }
    });

    $('#tags-list').addEventListener('click', (ev) => {
      const chip = ev.target.closest('[data-tag]');
      if (chip) {
        openTagSearch(chip.dataset.tag);
      }
    });

    // Multi-Tabs Bar clicks
    $('#tabs-bar').addEventListener('click', (ev) => {
      const closeBtn = ev.target.closest('[data-close-tab]');
      if (closeBtn) {
        closeTab(closeBtn.dataset.closeTab, ev);
        return;
      }
      const tabEl = ev.target.closest('[data-tab-id]');
      if (tabEl) {
        activateTab(tabEl.dataset.tabId);
      }
    });

    $('#tabs-bar').addEventListener('auxclick', (ev) => {
      if (ev.button === 1) {
        const tabEl = ev.target.closest('[data-tab-id]');
        if (tabEl) {
          ev.preventDefault();
          closeTab(tabEl.dataset.tabId, ev);
        }
      }
    });

    $('#btn-new-tab').addEventListener('click', createBlankTab);

    // Note Toolbar Controls
    $$('.mode-btn').forEach((btn) => {
      btn.addEventListener('click', () => {
        const tab = getActiveTab();
        if (!tab || tab.type !== 'note') return;
        tab.mode = btn.dataset.mode;
        renderWorkspaceView();
        if (tab.mode === 'edit' || tab.mode === 'split') {
          const ed = ensureCMEditor();
          if (ed) setTimeout(() => ed.focus(), 20);
        }
      });
    });

    $('#btn-save-note').addEventListener('click', saveActiveNote);

    $('#input-upload-img').addEventListener('change', (ev) => {
      const f = ev.target.files && ev.target.files[0];
      if (f) uploadAndInsertImage(f);
      ev.target.value = '';
    });

    // Format bar actions (CodeMirror handles input, Tab indent, paste, Ctrl+S)

    $$('.fmt-btn').forEach((btn) => {
      btn.addEventListener('click', () => {
        switch (btn.dataset.fmt) {
          case 'h2': insertAtEditorCursor('\n## '); break;
          case 'h3': insertAtEditorCursor('\n### '); break;
          case 'bold': insertAtEditorCursor('**', '**'); break;
          case 'highlight': insertAtEditorCursor('==', '=='); break;
          case 'wikilink': insertAtEditorCursor('[[', ']]'); break;
          case 'todo': insertAtEditorCursor('\n- [ ] '); break;
          case 'code': insertAtEditorCursor('\n```\n', '\n```\n'); break;
          case 'callout': insertAtEditorCursor('\n> [!NOTE] 提示\n> '); break;
        }
      });
    });

    // Preview interactions: WikiLinks, Images Lightbox, Copy Code, Inline Tags, Task Checkboxes
    $('#markdown-preview').addEventListener('click', async (ev) => {
      const wikiEl = ev.target.closest('[data-wikilink]');
      if (wikiEl) {
        ev.preventDefault();
        await handleWikiLinkClick(wikiEl.dataset.wikilink, ev);
        return;
      }

      const imgEl = ev.target.closest('img.md-image');
      if (imgEl) {
        $('#lightbox-img').src = imgEl.src;
        $('#lightbox').classList.remove('hidden');
        return;
      }

      const copyBtn = ev.target.closest('.copy-code-btn');
      if (copyBtn) {
        const raw = decodeURIComponent(copyBtn.dataset.rawCode || '');
        navigator.clipboard.writeText(raw).then(() => {
          copyBtn.textContent = '已复制 ✓';
          setTimeout(() => (copyBtn.textContent = '复制'), 1500);
        });
        return;
      }

      const tagEl = ev.target.closest('.inline-tag');
      if (tagEl) {
        openTagSearch(tagEl.dataset.tag);
        return;
      }

      const checkbox = ev.target.closest('.task-checkbox');
      if (checkbox) {
        const tab = getActiveTab();
        if (!tab || tab.type !== 'note') return;
        const taskText = checkbox.dataset.taskText;
        const checked = checkbox.checked;
        const escaped = taskText.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
        const re = new RegExp(`(\\[)[ xX](\\]\\s+${escaped})`);
        const updated = tab.content.replace(re, `$1${checked ? 'x' : ' '}$2`);
        if (updated !== tab.content) {
          tab.content = updated;
          await saveActiveNote();
        }
      }
    });

    $('#lightbox').addEventListener('click', () => $('#lightbox').classList.add('hidden'));

    // Outline & Backlinks clicks
    $('#outline-list').addEventListener('click', (ev) => {
      const item = ev.target.closest('[data-goto-anchor]');
      if (item) {
        const el = document.getElementById(item.dataset.gotoAnchor);
        if (el) el.scrollIntoView({ behavior: 'smooth', block: 'start' });
        closeMobileDrawers();
      }
    });

    $('#backlinks-list').addEventListener('click', (ev) => {
      const card = ev.target.closest('[data-open-backlink]');
      if (card) {
        openFileInTab(card.dataset.openBacklink, 'note', { forceNewTab: ev.ctrlKey || ev.metaKey });
      }
    });

    // Vault Modal events
    $('#vault-modal').addEventListener('click', async (ev) => {
      const selBtn = ev.target.closest('[data-select-vault]');
      if (selBtn) {
        await switchToVault(selBtn.dataset.selectVault);
        return;
      }

      const renBtn = ev.target.closest('[data-rename-vault]');
      if (renBtn) {
        const id = renBtn.dataset.renameVault;
        const oldName = renBtn.dataset.vaultName || '';
        const next = await openInputModal({
          title: '重命名 Vault 显示名称',
          label: '仅修改应用内显示别名，不会改动飞牛磁盘目录名：',
          defaultValue: oldName,
          submitText: '保存',
        });
        if (!next || !next.trim() || next.trim() === oldName) return;
        try {
          await api('/api/vaults/rename', {
            method: 'POST',
            json: { id, name: next.trim() },
          });
          const refreshed = await api('/api/vaults');
          state.vaults = refreshed.vaults || [];
          renderVaultModalContent(refreshed);
          if (state.activeVault && state.activeVault.id === id) {
            state.activeVault.name = next.trim();
            $('#current-vault-name').textContent = next.trim();
          }
          showToast('已更新 Vault 名称');
        } catch (e) {
          showVaultModalError(e.message);
        }
        return;
      }

      const rmBtn = ev.target.closest('[data-remove-vault]');
      if (rmBtn) {
        const ok = await openConfirmModal({
          title: '移除 Vault',
          message: '确定从已保存列表中移除此 Vault 吗？（不会删除任何原始笔记文件）',
          target: rmBtn.dataset.vaultName || '',
          confirmText: '确认移除',
        });
        if (!ok) return;
        try {
          const data = await api('/api/vaults?id=' + encodeURIComponent(rmBtn.dataset.removeVault), { method: 'DELETE' });
          const refreshed = await api('/api/vaults');
          renderVaultModalContent(refreshed);
          if (data.vaults.length > 0) {
            await refreshVaultListAndLoad();
          }
        } catch (e) {
          showVaultModalError(e.message);
        }
        return;
      }

      const candBtn = ev.target.closest('[data-bind-candidate]');
      if (candBtn) {
        bindVaultByPath(candBtn.dataset.bindCandidate);
        return;
      }

      const subBrowse = ev.target.closest('[data-browse-sub]');
      if (subBrowse) {
        browseFSPath(subBrowse.dataset.browseSub);
        return;
      }

      const subBind = ev.target.closest('[data-bind-sub]');
      if (subBind) {
        bindVaultByPath(subBind.dataset.bindSub);
      }
    });

    $('#btn-browse-path').addEventListener('click', () => browseFSPath($('#vault-path-input').value));
    $('#btn-bind-path').addEventListener('click', () => bindVaultByPath($('#vault-path-input').value));
    $('#btn-fs-up').addEventListener('click', () => {
      if (state.fsParentPath) browseFSPath(state.fsParentPath);
    });

    // Global Keyboard Shortcuts
    window.addEventListener('keydown', (ev) => {
      if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === 's') {
        if (state.authenticated) {
          ev.preventDefault();
          saveActiveNote();
        }
      } else if ((ev.ctrlKey || ev.metaKey) && (ev.key.toLowerCase() === 'k' || ev.key.toLowerCase() === 'o')) {
        if (state.authenticated) {
          ev.preventDefault();
          $('#btn-quick-search').click();
        }
      } else if (ev.key === 'Escape') {
        closeContextMenu();
        closeVaultSwitcherMenu();
        closeInputModal(null);
        closeConfirmModal(false);
        $('#appearance-modal').classList.add('hidden');
        $('#lightbox').classList.add('hidden');
      }
    });
  }

  function switchSidebarTab(panelName) {
    $$('.side-tab').forEach((b) => b.classList.toggle('active', b.dataset.panel === panelName));
    $$('.side-panel').forEach((p) => p.classList.toggle('active', p.id === 'panel-' + panelName));
  }

  bindEvents();
  checkBootstrap();
})();
