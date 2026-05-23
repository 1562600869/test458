const App = {
    currentUser: null,
    currentFolder: 0,
    currentDoc: null,
    currentDocContent: '',
    currentDocVersion: 1,
    folderPath: [],
    activeTab: 'edit',
    nodes: [],
    allNodes: [],
    comments: [],
    versions: [],
    permissions: [],
    users: [],
    hasLock: false,
    heartbeatTimer: null,

    async init() {
        await this.checkAuth();
        if (!this.currentUser) {
            this.renderAuth();
        } else {
            await this.loadUsers();
            await this.loadAllNodes();
            this.renderMain();
            this.loadNodes();
        }
    },

    async api(url, method = 'GET', data = null) {
        const options = {
            method,
            headers: {
                'Content-Type': 'application/json',
            },
        };
        if (data !== null) {
            options.body = JSON.stringify(data);
        }
        try {
            const res = await fetch(url, options);
            const result = await res.json();
            if (!res.ok) {
                throw new Error(result.error || '请求失败');
            }
            return result;
        } catch (e) {
            this.showToast(e.message, 'error');
            throw e;
        }
    },

    showToast(message, type = 'success') {
        const existing = document.querySelector('.toast');
        if (existing) existing.remove();
        const toast = document.createElement('div');
        toast.className = `toast ${type}`;
        toast.textContent = message;
        document.body.appendChild(toast);
        setTimeout(() => toast.remove(), 3000);
    },

    async checkAuth() {
        try {
            this.currentUser = await this.api('/api/me');
        } catch (e) {
            this.currentUser = null;
        }
    },

    async loadUsers() {
        this.users = await this.api('/api/users');
    },

    async loadAllNodes() {
        const rootNodes = await this.api('/api/nodes?parent_id=0');
        this.allNodes = rootNodes;
    },

    renderAuth() {
        const app = document.getElementById('app');
        app.innerHTML = `
            <div class="auth-container">
                <div class="auth-box">
                    <h1 id="auth-title">登录</h1>
                    <div id="auth-form">
                        <div class="form-group">
                            <label>用户名</label>
                            <input type="text" id="username" placeholder="请输入用户名">
                        </div>
                        <div class="form-group">
                            <label>密码</label>
                            <input type="password" id="password" placeholder="请输入密码">
                        </div>
                        <button class="btn btn-primary" id="auth-btn">登录</button>
                    </div>
                    <div class="auth-switch">
                        <span id="auth-switch-text">还没有账号？</span>
                        <a id="auth-switch">立即注册</a>
                    </div>
                    <div style="margin-top: 20px; padding: 12px; background: #f8f9fa; border-radius: 6px; font-size: 12px; color: #666;">
                        <strong>测试账号：</strong><br>
                        admin / admin123<br>
                        alice / alice123
                    </div>
                </div>
            </div>
        `;

        let isLogin = true;
        const switchBtn = document.getElementById('auth-switch');
        const title = document.getElementById('auth-title');
        const btn = document.getElementById('auth-btn');
        const switchText = document.getElementById('auth-switch-text');

        switchBtn.addEventListener('click', () => {
            isLogin = !isLogin;
            title.textContent = isLogin ? '登录' : '注册';
            btn.textContent = isLogin ? '登录' : '注册';
            switchText.textContent = isLogin ? '还没有账号？' : '已有账号？';
            switchBtn.textContent = isLogin ? '立即注册' : '立即登录';
        });

        btn.addEventListener('click', async () => {
            const username = document.getElementById('username').value.trim();
            const password = document.getElementById('password').value;
            if (!username || !password) {
                this.showToast('请填写用户名和密码', 'error');
                return;
            }
            try {
                await this.api(isLogin ? '/api/login' : '/api/register', 'POST', { username, password });
                this.showToast(isLogin ? '登录成功' : '注册成功');
                this.init();
            } catch (e) {}
        });
    },

    renderMain() {
        const app = document.getElementById('app');
        app.innerHTML = `
            <div class="main-container">
                <div class="sidebar">
                    <div class="sidebar-header">
                        <h2>📚 文档中心</h2>
                        <div class="user-info">
                            <span id="user-name">${this.currentUser.username}</span>
                            <a style="color: #95a5a6; margin-left: 10px; cursor: pointer;" id="logout-btn">退出</a>
                        </div>
                    </div>
                    <div class="sidebar-actions">
                        <button class="btn" id="new-folder-btn">📁 新建文件夹</button>
                        <button class="btn" id="new-doc-btn">📄 新建文档</button>
                    </div>
                    <div class="sidebar-search">
                        <input type="text" id="search-input" placeholder="🔍 搜索文档...">
                    </div>
                    <div class="folder-tree" id="folder-tree"></div>
                </div>
                <div class="content">
                    <div class="breadcrumb" id="breadcrumb"></div>
                    <div id="content-area"></div>
                </div>
            </div>
        `;

        document.getElementById('logout-btn').addEventListener('click', async () => {
            await this.api('/api/logout', 'POST');
            this.currentUser = null;
            this.stopHeartbeat();
            this.renderAuth();
        });

        document.getElementById('new-folder-btn').addEventListener('click', () => this.showCreateModal('folder'));
        document.getElementById('new-doc-btn').addEventListener('click', () => this.showCreateModal('doc'));

        const searchInput = document.getElementById('search-input');
        let searchTimer = null;
        searchInput.addEventListener('input', () => {
            clearTimeout(searchTimer);
            const q = searchInput.value.trim();
            if (q) {
                searchTimer = setTimeout(() => this.search(q), 300);
            } else {
                this.loadNodes();
            }
        });
    },

    async search(q) {
        try {
            const results = await this.api(`/api/search?q=${encodeURIComponent(q)}`);
            const contentArea = document.getElementById('content-area');
            contentArea.innerHTML = `
                <div class="content-header">
                    <h1>搜索结果："${q}"</h1>
                </div>
                <div class="file-list">
                    ${results.length === 0 ? `
                        <div class="empty-state">
                            <div class="icon">🔍</div>
                            <p>没有找到相关文档</p>
                        </div>
                    ` : `
                        <div class="search-results">
                            ${results.map(r => `
                                <div class="search-result-item" data-id="${r.node_id}" data-type="doc">
                                    <div class="search-result-title">${r.title_snippet}</div>
                                    <div class="search-result-snippet">${r.content_snippet}</div>
                                    <div style="margin-top: 4px; font-size: 11px; color: #999;">
                                        ${r.is_public ? '<span class="badge badge-public">公开</span>' : '<span class="badge badge-private">私有</span>'}
                                        · ${r.owner_name}
                                    </div>
                                </div>
                            `).join('')}
                        </div>
                    `}
                </div>
            `;
            contentArea.querySelectorAll('.search-result-item').forEach(item => {
                item.addEventListener('click', () => {
                    const id = parseInt(item.dataset.id);
                    this.openDoc(id);
                });
            });
        } catch (e) {}
    },

    async loadNodes(parentId = null) {
        if (parentId !== null) {
            this.currentFolder = parentId;
        }
        try {
            this.nodes = await this.api(`/api/nodes?parent_id=${this.currentFolder}`);
            this.renderBreadcrumb();
            this.renderFileList();
            this.renderTree();
        } catch (e) {}
    },

    async renderTree() {
        const tree = document.getElementById('folder-tree');
        tree.innerHTML = `
            <div class="tree-item ${this.currentFolder === 0 ? 'active' : ''}" data-id="0" data-type="folder">
                <span class="icon">🏠</span>
                <span>根目录</span>
            </div>
            ${this.renderTreeItems(this.allNodes, 0)}
        `;
        tree.querySelectorAll('.tree-item').forEach(item => {
            item.addEventListener('click', (e) => {
                e.stopPropagation();
                const id = parseInt(item.dataset.id);
                const type = item.dataset.type;
                if (type === 'folder') {
                    this.currentFolder = id;
                    this.loadNodes(id);
                } else {
                    this.openDoc(id);
                }
            });
        });
    },

    renderTreeItems(nodes, level) {
        return nodes.map(node => {
            const indent = level * 15;
            const isActive = (node.type === 'doc' && this.currentDoc === node.id) ||
                           (node.type === 'folder' && this.currentFolder === node.id);
            return `
                <div class="tree-item ${node.type} ${isActive ? 'active' : ''} ${!node.is_public ? 'private' : ''}"
                     data-id="${node.id}" data-type="${node.type}"
                     style="padding-left: ${20 + indent}px">
                    <span class="icon">${node.type === 'folder' ? '📁' : '📄'}</span>
                    <span>${node.name}</span>
                </div>
            `;
        }).join('');
    },

    renderBreadcrumb() {
        const breadcrumb = document.getElementById('breadcrumb');
        breadcrumb.innerHTML = `
            <span data-id="0">🏠 根目录</span>
            ${this.folderPath.map(item => `
                <span>/</span>
                <span data-id="${item.id}">${item.name}</span>
            `).join('')}
        `;
        breadcrumb.querySelectorAll('span[data-id]').forEach(span => {
            span.addEventListener('click', () => {
                const id = parseInt(span.dataset.id);
                this.currentFolder = id;
                this.loadNodes(id);
            });
        });
    },

    renderFileList() {
        const contentArea = document.getElementById('content-area');
        if (this.currentDoc) {
            this.renderEditor();
            return;
        }

        contentArea.innerHTML = `
            <div class="content-header">
                <h1>${this.currentFolder === 0 ? '根目录' : this.folderPath[this.folderPath.length - 1]?.name || ''}</h1>
                <div class="content-actions">
                    <button class="btn btn-sm" id="btn-new-folder">📁 新建文件夹</button>
                    <button class="btn btn-sm" id="btn-new-doc">📄 新建文档</button>
                </div>
            </div>
            <div class="file-list">
                ${this.nodes.length === 0 ? `
                    <div class="empty-state">
                        <div class="icon">📂</div>
                        <p>此目录为空</p>
                        <p style="margin-top: 10px;">点击上方按钮创建文件夹或文档</p>
                    </div>
                ` : `
                    <div class="file-grid">
                        ${this.nodes.map(node => `
                            <div class="file-card ${node.type}" data-id="${node.id}" data-type="${node.type}">
                                <span class="icon">${node.type === 'folder' ? '📁' : '📄'}</span>
                                <div class="file-card-info">
                                    <div class="file-card-name">${node.name}</div>
                                    <div class="file-card-meta">
                                        ${node.is_public ? '<span class="badge badge-public">公开</span>' : '<span class="badge badge-private">私有</span>'}
                                        · ${node.owner_name}
                                        · ${node.updated_at}
                                    </div>
                                </div>
                            </div>
                        `).join('')}
                    </div>
                `}
            </div>
        `;

        document.getElementById('btn-new-folder').addEventListener('click', () => this.showCreateModal('folder'));
        document.getElementById('btn-new-doc').addEventListener('click', () => this.showCreateModal('doc'));

        contentArea.querySelectorAll('.file-card').forEach(card => {
            card.addEventListener('click', () => {
                const id = parseInt(card.dataset.id);
                const type = card.dataset.type;
                if (type === 'folder') {
                    this.currentFolder = id;
                    this.loadNodes(id);
                } else {
                    this.openDoc(id);
                }
            });
        });
    },

    async openDoc(nodeId) {
        this.stopHeartbeat();
        try {
            const doc = await this.api(`/api/docs/${nodeId}`);
            this.currentDoc = nodeId;
            this.currentDocContent = doc.content;
            this.currentDocVersion = doc.version;
            this.hasLock = false;

            if (doc.can_write && !doc.is_locked) {
                try {
                    const lockResult = await this.api(`/api/docs/${nodeId}/lock`, 'POST');
                    this.currentDocVersion = lockResult.version;
                    this.hasLock = true;
                    this.startHeartbeat(nodeId);
                } catch (e) {}
            }

            this.renderEditor();
            this.renderTree();
        } catch (e) {}
    },

    startHeartbeat(nodeId) {
        this.stopHeartbeat();
        this.heartbeatTimer = setInterval(async () => {
            try {
                await this.api(`/api/docs/${nodeId}/lock`, 'POST');
            } catch (e) {
                this.hasLock = false;
                this.stopHeartbeat();
            }
        }, 300000);
    },

    stopHeartbeat() {
        if (this.heartbeatTimer) {
            clearInterval(this.heartbeatTimer);
            this.heartbeatTimer = null;
        }
        if (this.currentDoc && this.hasLock) {
            this.api(`/api/docs/${this.currentDoc}/unlock`, 'POST').catch(() => {});
            this.hasLock = false;
        }
    },

    renderEditor() {
        const contentArea = document.getElementById('content-area');
        const docInfo = this.nodes.find(n => n.id === this.currentDoc) || {};
        contentArea.innerHTML = `
            <div class="content-header">
                <h1>${docInfo.name || '文档'}</h1>
                <div class="content-actions">
                    <span class="lock-badge ${this.hasLock ? '' : 'locked'}" id="lock-badge">
                        ${this.hasLock ? '🔓 可编辑' : '🔒 只读'}
                    </span>
                    <button class="btn btn-sm btn-success" id="btn-save" ${!this.hasLock ? 'disabled style="opacity:0.5"' : ''}>💾 保存</button>
                    <button class="btn btn-sm" id="btn-back">← 返回</button>
                    <div class="dropdown">
                        <button class="btn btn-sm" id="btn-more">⋯</button>
                        <div class="dropdown-menu" id="more-menu" style="display:none;">
                            <div class="dropdown-item" id="btn-rename">✏️ 重命名</div>
                            <div class="dropdown-item" id="btn-public">${docInfo.is_public ? '🔒 设为私有' : '🌍 设为公开'}</div>
                            <div class="dropdown-item" id="btn-permissions">👥 权限管理</div>
                            <div class="dropdown-item danger" id="btn-delete">🗑️ 删除</div>
                        </div>
                    </div>
                </div>
            </div>
            <div class="version-info">
                <span>当前版本：v${this.currentDocVersion}</span>
                <span id="save-status"></span>
            </div>
            <div class="tabs">
                <div class="tab active" data-tab="edit">编辑</div>
                <div class="tab" data-tab="comments">评论 (${this.comments.length})</div>
                <div class="tab" data-tab="versions">版本历史</div>
                <div class="tab" data-tab="permissions">权限</div>
            </div>
            <div class="tab-content" id="tab-content"></div>
        `;

        document.querySelectorAll('.tab').forEach(tab => {
            tab.addEventListener('click', () => {
                document.querySelectorAll('.tab').forEach(t => t.classList.remove('active'));
                tab.classList.add('active');
                this.activeTab = tab.dataset.tab;
                this.renderTabContent();
            });
        });

        document.getElementById('btn-back').addEventListener('click', () => {
            this.stopHeartbeat();
            this.currentDoc = null;
            this.activeTab = 'edit';
            this.loadNodes();
        });

        document.getElementById('btn-more').addEventListener('click', (e) => {
            e.stopPropagation();
            const menu = document.getElementById('more-menu');
            menu.style.display = menu.style.display === 'none' ? 'block' : 'none';
        });

        document.addEventListener('click', () => {
            const menu = document.getElementById('more-menu');
            if (menu) menu.style.display = 'none';
        });

        document.getElementById('btn-rename').addEventListener('click', () => this.showRenameModal());
        document.getElementById('btn-public').addEventListener('click', () => this.togglePublic());
        document.getElementById('btn-permissions').addEventListener('click', () => {
            this.activeTab = 'permissions';
            document.querySelectorAll('.tab').forEach(t => t.classList.remove('active'));
            document.querySelector('[data-tab="permissions"]').classList.add('active');
            this.renderTabContent();
        });
        document.getElementById('btn-delete').addEventListener('click', () => this.deleteNode());

        if (this.hasLock) {
            document.getElementById('btn-save').addEventListener('click', () => this.saveDoc());
        }

        this.renderTabContent();
    },

    async renderTabContent() {
        const tabContent = document.getElementById('tab-content');
        switch (this.activeTab) {
            case 'edit':
                tabContent.innerHTML = `
                    <div class="editor-container">
                        <div class="editor-toolbar">
                            <button class="btn" data-md="bold">**粗体**</button>
                            <button class="btn" data-md="italic">*斜体*</button>
                            <button class="btn" data-md="h1"># H1</button>
                            <button class="btn" data-md="h2">## H2</button>
                            <button class="btn" data-md="link">[链接]()</button>
                            <button class="btn" data-md="code">\`代码\`</button>
                            <button class="btn" data-md="quote">> 引用</button>
                            <button class="btn" data-md="ul">- 列表</button>
                            <button class="btn" data-md="ol">1. 列表</button>
                        </div>
                        <div class="editor-main">
                            <div class="editor-area">
                                <textarea class="editor-textarea" id="editor" placeholder="在此输入 Markdown...">${this.escapeHtml(this.currentDocContent)}</textarea>
                            </div>
                            <div class="preview-area">
                                <div class="markdown-content" id="preview"></div>
                            </div>
                        </div>
                    </div>
                `;
                const editor = document.getElementById('editor');
                const preview = document.getElementById('preview');
                preview.innerHTML = this.renderMarkdown(this.currentDocContent);

                editor.addEventListener('input', () => {
                    this.currentDocContent = editor.value;
                    preview.innerHTML = this.renderMarkdown(this.currentDocContent);
                    document.getElementById('save-status').textContent = '● 有未保存的更改';
                });

                editor.addEventListener('keydown', (e) => {
                    if ((e.ctrlKey || e.metaKey) && e.key === 's') {
                        e.preventDefault();
                        if (this.hasLock) this.saveDoc();
                    }
                });

                document.querySelectorAll('.editor-toolbar .btn').forEach(btn => {
                    btn.addEventListener('click', () => {
                        const type = btn.dataset.md;
                        this.insertMarkdown(type);
                    });
                });
                break;

            case 'comments':
                await this.loadComments();
                tabContent.innerHTML = this.renderComments();
                this.bindCommentEvents();
                break;

            case 'versions':
                await this.loadVersions();
                tabContent.innerHTML = this.renderVersions();
                this.bindVersionEvents();
                break;

            case 'permissions':
                await this.loadPermissions();
                tabContent.innerHTML = this.renderPermissions();
                this.bindPermissionEvents();
                break;
        }
    },

    insertMarkdown(type) {
        const editor = document.getElementById('editor');
        const start = editor.selectionStart;
        const end = editor.selectionEnd;
        const text = editor.value;
        const selected = text.substring(start, end);

        let insert = '';
        let cursorOffset = 0;

        switch (type) {
            case 'bold':
                insert = `**${selected || '粗体'}**`;
                cursorOffset = selected ? 0 : -2;
                break;
            case 'italic':
                insert = `*${selected || '斜体'}*`;
                cursorOffset = selected ? 0 : -1;
                break;
            case 'h1':
                insert = `# ${selected || '标题'}`;
                break;
            case 'h2':
                insert = `## ${selected || '标题'}`;
                break;
            case 'link':
                insert = `[${selected || '链接'}](url)`;
                cursorOffset = selected ? -1 : -5;
                break;
            case 'code':
                insert = `\`${selected || '代码'}\``;
                cursorOffset = selected ? 0 : -1;
                break;
            case 'quote':
                insert = `> ${selected || '引用'}`;
                break;
            case 'ul':
                insert = `- ${selected || '列表项'}`;
                break;
            case 'ol':
                insert = `1. ${selected || '列表项'}`;
                break;
        }

        editor.value = text.substring(0, start) + insert + text.substring(end);
        const newPos = start + insert.length + cursorOffset;
        editor.focus();
        editor.setSelectionRange(newPos, newPos);
        editor.dispatchEvent(new Event('input'));
    },

    renderMarkdown(text) {
        if (!text) return '';

        let html = text;

        html = html.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

        const codeBlocks = [];
        html = html.replace(/```([\s\S]*?)```/g, (match, code) => {
            codeBlocks.push(`<pre><code>${code}</code></pre>`);
            return `\u0000CODEBLOCK${codeBlocks.length - 1}\u0000`;
        });

        const inlineCodes = [];
        html = html.replace(/`([^`]+)`/g, (match, code) => {
            inlineCodes.push(`<code>${code}</code>`);
            return `\u0000INLINECODE${inlineCodes.length - 1}\u0000`;
        });

        const lines = html.split('\n');
        let inList = false;
        let inOrderedList = false;
        let inBlockquote = false;
        let output = [];

        for (let i = 0; i < lines.length; i++) {
            let line = lines[i];

            if (line.match(/^\s*###\s+/)) {
                if (inList) { output.push('</ul>'); inList = false; }
                if (inOrderedList) { output.push('</ol>'); inOrderedList = false; }
                if (inBlockquote) { output.push('</blockquote>'); inBlockquote = false; }
                line = '<h3>' + line.replace(/^\s*###\s+/, '') + '</h3>';
            } else if (line.match(/^\s*##\s+/)) {
                if (inList) { output.push('</ul>'); inList = false; }
                if (inOrderedList) { output.push('</ol>'); inOrderedList = false; }
                if (inBlockquote) { output.push('</blockquote>'); inBlockquote = false; }
                line = '<h2>' + line.replace(/^\s*##\s+/, '') + '</h2>';
            } else if (line.match(/^\s*#\s+/)) {
                if (inList) { output.push('</ul>'); inList = false; }
                if (inOrderedList) { output.push('</ol>'); inOrderedList = false; }
                if (inBlockquote) { output.push('</blockquote>'); inBlockquote = false; }
                line = '<h1>' + line.replace(/^\s*#\s+/, '') + '</h1>';
            }

            if (line.includes('\u0000CODEBLOCK')) {
                if (inList) { output.push('</ul>'); inList = false; }
                if (inOrderedList) { output.push('</ol>'); inOrderedList = false; }
                if (inBlockquote) { output.push('</blockquote>'); inBlockquote = false; }
                if (line !== '') output.push(line);
                continue;
            }

            line = line.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
            line = line.replace(/\*([^*]+)\*/g, '<em>$1</em>');
            line = line.replace(/~~([^~]+)~~/g, '<del>$1</del>');

            line = line.replace(/\[([^\]]+)\]\(([^)]+)\)/g, '<a href="$2" target="_blank">$1</a>');

            if (line.match(/^\s*-\s+/) || line.match(/^\s*\*\s+/) || line.match(/^\s*\+\s+/)) {
                if (!inList) {
                    if (inOrderedList) { output.push('</ol>'); inOrderedList = false; }
                    output.push('<ul>');
                    inList = true;
                }
                line = '<li>' + line.replace(/^\s*[-*+]\s+/, '') + '</li>';
            } else if (line.match(/^\s*\d+\.\s+/)) {
                if (!inOrderedList) {
                    if (inList) { output.push('</ul>'); inList = false; }
                    output.push('<ol>');
                    inOrderedList = true;
                }
                line = '<li>' + line.replace(/^\s*\d+\.\s+/, '') + '</li>';
            } else if (line.match(/^\s*>\s?/)) {
                if (!inBlockquote) {
                    if (inList) { output.push('</ul>'); inList = false; }
                    if (inOrderedList) { output.push('</ol>'); inOrderedList = false; }
                    output.push('<blockquote>');
                    inBlockquote = true;
                }
                line = line.replace(/^\s*>\s?/, '');
            } else if (line.match(/^\s*\|(.+)\|\s*$/)) {
                if (inList) { output.push('</ul>'); inList = false; }
                if (inOrderedList) { output.push('</ol>'); inOrderedList = false; }
                if (inBlockquote) { output.push('</blockquote>'); inBlockquote = false; }
                if (i === 0 || !lines[i-1].match(/^\s*\|(.+)\|\s*$/)) {
                    output.push('<table>');
                }
                const cells = line.trim().slice(1, -1).split('|').map(c => c.trim());
                if (i < lines.length - 1 && lines[i+1].match(/^\s*\|[-:|]+\|\s*$/)) {
                    line = '<thead><tr>' + cells.map(c => `<th>${c}</th>`).join('') + '</tr></thead>';
                    i++;
                } else {
                    line = '<tr>' + cells.map(c => `<td>${c}</td>`).join('') + '</tr>';
                }
                if (i === lines.length - 1 || !lines[i+1]?.match(/^\s*\|(.+)\|\s*$/)) {
                    line += '</table>';
                }
            } else if (line.match(/^\s*---+\s*$/)) {
                if (inList) { output.push('</ul>'); inList = false; }
                if (inOrderedList) { output.push('</ol>'); inOrderedList = false; }
                if (inBlockquote) { output.push('</blockquote>'); inBlockquote = false; }
                line = '<hr>';
            } else if (line.trim() === '') {
                if (inList) { output.push('</ul>'); inList = false; }
                if (inOrderedList) { output.push('</ol>'); inOrderedList = false; }
                if (inBlockquote) { output.push('</blockquote>'); inBlockquote = false; }
                line = '';
            } else if (!line.match(/^<h[1-6]/) && !line.includes('\u0000CODEBLOCK') && !line.match(/^<table>/)) {
                if (inList) { output.push('</ul>'); inList = false; }
                if (inOrderedList) { output.push('</ol>'); inOrderedList = false; }
                if (inBlockquote) { output.push('</blockquote>'); inBlockquote = false; }
                if (line !== '') {
                    line = '<p>' + line + '</p>';
                }
            }

            if (line !== '') output.push(line);
        }

        if (inList) output.push('</ul>');
        if (inOrderedList) output.push('</ol>');
        if (inBlockquote) output.push('</blockquote>');

        let result = output.join('\n');

        result = result.replace(/\u0000INLINECODE(\d+)\u0000/g, (match, idx) => {
            return inlineCodes[parseInt(idx)];
        });

        result = result.replace(/\u0000CODEBLOCK(\d+)\u0000/g, (match, idx) => {
            return codeBlocks[parseInt(idx)];
        });

        return result;
    },

    escapeHtml(text) {
        const div = document.createElement('div');
        div.textContent = text;
        return div.innerHTML;
    },

    async saveDoc() {
        if (!this.hasLock) {
            this.showToast('没有编辑权限', 'error');
            return;
        }
        const btn = document.getElementById('btn-save');
        const originalText = btn.textContent;
        btn.innerHTML = '<span class="spinner"></span> 保存中...';
        btn.disabled = true;

        try {
            const message = prompt('保存说明（可选）：', '');
            const result = await this.api(`/api/docs/${this.currentDoc}`, 'PUT', {
                content: this.currentDocContent,
                version: this.currentDocVersion,
                message: message || ''
            });
            this.currentDocVersion = result.version;
            this.hasLock = false;
            this.stopHeartbeat();
            document.getElementById('save-status').textContent = '✓ 已保存';
            document.getElementById('lock-badge').className = 'lock-badge locked';
            document.getElementById('lock-badge').textContent = '🔒 只读';
            btn.textContent = '💾 保存';
            btn.disabled = true;
            btn.style.opacity = '0.5';
            this.showToast('保存成功');
            this.loadAllNodes();
        } catch (e) {
            if (e.message === '版本冲突') {
                this.showConflictModal();
            }
        } finally {
            btn.textContent = originalText;
            btn.disabled = false;
        }
    },

    async showConflictModal() {
        const modal = document.createElement('div');
        modal.className = 'modal-overlay conflict-modal';
        modal.innerHTML = `
            <div class="modal" style="width: 600px;">
                <h2>⚠️ 版本冲突</h2>
                <p>文档已被其他人更新，请选择如何处理：</p>
                <div class="diff">
                    <p><strong>当前服务器版本：</strong>比您的版本新</p>
                    <p><strong>您的版本：</strong>v${this.currentDocVersion}</p>
                </div>
                <div class="modal-actions">
                    <button class="btn btn-secondary" id="btn-cancel">取消</button>
                    <button class="btn btn-danger" id="btn-overwrite">强制覆盖</button>
                    <button class="btn btn-primary" id="btn-reload">重新加载</button>
                </div>
            </div>
        `;
        document.body.appendChild(modal);

        modal.querySelector('#btn-cancel').addEventListener('click', () => modal.remove());
        modal.querySelector('#btn-reload').addEventListener('click', async () => {
            modal.remove();
            const doc = await this.api(`/api/docs/${this.currentDoc}`);
            this.currentDocContent = doc.content;
            this.currentDocVersion = doc.version;
            this.renderEditor();
        });
        modal.querySelector('#btn-overwrite').addEventListener('click', async () => {
            modal.remove();
            const doc = await this.api(`/api/docs/${this.currentDoc}`);
            this.currentDocVersion = doc.version;
            this.saveDoc();
        });
    },

    async loadComments() {
        try {
            this.comments = await this.api(`/api/comments/${this.currentDoc}`);
        } catch (e) {
            this.comments = [];
        }
    },

    renderComments() {
        return `
            <div class="comments-section">
                <div class="comment-form">
                    <div class="form-group">
                        <textarea id="comment-input" rows="3" placeholder="写下你的评论..."></textarea>
                    </div>
                    <button class="btn btn-primary" id="btn-add-comment">发表评论</button>
                </div>
                <div class="comment-list">
                    ${this.comments.length === 0 ? `
                        <div class="empty-state">
                            <div class="icon">💬</div>
                            <p>还没有评论，快来抢沙发！</p>
                        </div>
                    ` : this.comments.map(c => this.renderCommentItem(c)).join('')}
                </div>
            </div>
        `;
    },

    renderCommentItem(c, isReply = false) {
        const canDelete = c.user_id === this.currentUser.id;
        return `
            <div class="${isReply ? 'reply-item' : 'comment-item'}" data-id="${c.id}">
                <div class="comment-header">
                    <span class="comment-author">${c.username}</span>
                    <span class="comment-time">${c.created_at}</span>
                </div>
                <div class="comment-content">${this.escapeHtml(c.content).replace(/\n/g, '<br>')}</div>
                <div class="comment-actions">
                    ${!isReply ? `<a class="reply-btn">回复</a>` : ''}
                    ${canDelete ? `<a class="delete">删除</a>` : ''}
                </div>
                <div class="reply-form" style="display:none;" id="reply-form-${c.id}">
                    <div class="form-group">
                        <textarea rows="2" placeholder="回复 ${c.username}..."></textarea>
                    </div>
                    <button class="btn btn-sm btn-primary btn-reply-submit">回复</button>
                    <button class="btn btn-sm btn-reply-cancel">取消</button>
                </div>
                ${c.replies && c.replies.length > 0 ? `
                    <div class="replies">
                        ${c.replies.map(r => this.renderCommentItem(r, true)).join('')}
                    </div>
                ` : ''}
            </div>
        `;
    },

    bindCommentEvents() {
        document.getElementById('btn-add-comment').addEventListener('click', async () => {
            const input = document.getElementById('comment-input');
            const content = input.value.trim();
            if (!content) return;
            try {
                await this.api(`/api/comments/${this.currentDoc}`, 'POST', { content, parent_id: 0 });
                input.value = '';
                await this.loadComments();
                this.activeTab = 'comments';
                this.renderTabContent();
                this.showToast('评论成功');
            } catch (e) {}
        });

        document.querySelectorAll('.reply-btn').forEach(btn => {
            btn.addEventListener('click', () => {
                const item = btn.closest('.comment-item');
                const id = item.dataset.id;
                const form = document.getElementById(`reply-form-${id}`);
                form.style.display = form.style.display === 'none' ? 'block' : 'none';
            });
        });

        document.querySelectorAll('.btn-reply-cancel').forEach(btn => {
            btn.addEventListener('click', () => {
                btn.closest('.reply-form').style.display = 'none';
            });
        });

        document.querySelectorAll('.btn-reply-submit').forEach(btn => {
            btn.addEventListener('click', async () => {
                const form = btn.closest('.reply-form');
                const item = btn.closest('.comment-item');
                const parentId = parseInt(item.dataset.id);
                const textarea = form.querySelector('textarea');
                const content = textarea.value.trim();
                if (!content) return;
                try {
                    await this.api(`/api/comments/${this.currentDoc}`, 'POST', { content, parent_id: parentId });
                    await this.loadComments();
                    this.activeTab = 'comments';
                    this.renderTabContent();
                    this.showToast('回复成功');
                } catch (e) {}
            });
        });

        document.querySelectorAll('.comment-actions .delete').forEach(btn => {
            btn.addEventListener('click', async () => {
                if (!confirm('确定要删除这条评论吗？')) return;
                const item = btn.closest('.comment-item');
                const id = parseInt(item.dataset.id);
                try {
                    await this.api(`/api/comments/${this.currentDoc}/delete/${id}`, 'POST');
                    await this.loadComments();
                    this.activeTab = 'comments';
                    this.renderTabContent();
                    this.showToast('删除成功');
                } catch (e) {}
            });
        });
    },

    async loadVersions() {
        try {
            this.versions = await this.api(`/api/versions/${this.currentDoc}`);
        } catch (e) {
            this.versions = [];
        }
    },

    renderVersions() {
        return `
            <div class="versions-list">
                ${this.versions.length === 0 ? `
                    <div class="empty-state">
                        <div class="icon">📜</div>
                        <p>还没有历史版本</p>
                    </div>
                ` : this.versions.map((v, idx) => `
                    <div class="version-item">
                        <div class="version-info-main">
                            <div class="version-number">
                                v${v.version}
                                ${idx === 0 ? '<span class="badge badge-public" style="margin-left: 8px;">当前</span>' : ''}
                            </div>
                            <div class="version-meta">${v.username} · ${v.created_at}</div>
                            ${v.message ? `<div class="version-message">${this.escapeHtml(v.message)}</div>` : ''}
                        </div>
                        <div style="display: flex; gap: 8px;">
                            <button class="btn btn-sm btn-secondary" data-view="${v.id}">查看</button>
                            ${idx !== 0 ? `<button class="btn btn-sm btn-primary" data-rollback="${v.id}">回滚到此版本</button>` : ''}
                        </div>
                    </div>
                `).join('')}
            </div>
        `;
    },

    bindVersionEvents() {
        document.querySelectorAll('[data-view]').forEach(btn => {
            btn.addEventListener('click', async () => {
                const id = parseInt(btn.dataset.view);
                try {
                    const v = await this.api(`/api/versions/${this.currentDoc}/${id}`);
                    this.showVersionModal(v);
                } catch (e) {}
            });
        });

        document.querySelectorAll('[data-rollback]').forEach(btn => {
            btn.addEventListener('click', async () => {
                if (!confirm('确定要回滚到此版本吗？这将创建一个新的版本。')) return;
                const id = parseInt(btn.dataset.rollback);
                try {
                    const result = await this.api(`/api/rollback/${this.currentDoc}/${id}`, 'POST');
                    this.currentDocVersion = result.version;
                    const doc = await this.api(`/api/docs/${this.currentDoc}`);
                    this.currentDocContent = doc.content;
                    await this.loadVersions();
                    this.activeTab = 'versions';
                    this.renderTabContent();
                    this.showToast('回滚成功');
                } catch (e) {}
            });
        });
    },

    showVersionModal(v) {
        const modal = document.createElement('div');
        modal.className = 'modal-overlay';
        modal.innerHTML = `
            <div class="modal" style="width: 800px; max-width: 90%;">
                <h2>版本 v${v.version}</h2>
                <div style="margin-bottom: 12px; color: #888; font-size: 13px;">
                    ${v.username} · ${v.created_at}
                    ${v.message ? ` · ${this.escapeHtml(v.message)}` : ''}
                </div>
                <div style="max-height: 400px; overflow-y: auto; border: 1px solid #eee; padding: 16px; border-radius: 8px;">
                    <div class="markdown-content">${this.renderMarkdown(v.content)}</div>
                </div>
                <div class="modal-actions">
                    <button class="btn btn-secondary" id="btn-close">关闭</button>
                </div>
            </div>
        `;
        document.body.appendChild(modal);
        modal.querySelector('#btn-close').addEventListener('click', () => modal.remove());
        modal.addEventListener('click', (e) => {
            if (e.target === modal) modal.remove();
        });
    },

    async loadPermissions() {
        try {
            this.permissions = await this.api(`/api/nodes/${this.currentDoc}/permissions`);
        } catch (e) {
            this.permissions = [];
        }
    },

    renderPermissions() {
        const docInfo = this.nodes.find(n => n.id === this.currentDoc) || {};
        const isOwner = docInfo.owner_id === this.currentUser?.id;

        if (!isOwner) {
            return `
                <div class="empty-state">
                    <div class="icon">🔒</div>
                    <p>只有文档所有者可以管理权限</p>
                </div>
            `;
        }

        const availableUsers = this.users.filter(u =>
            u.id !== this.currentUser.id &&
            !this.permissions.some(p => p.user_id === u.id)
        );

        return `
            <div class="permissions-section">
                <div style="margin-bottom: 20px; padding: 16px; background: white; border-radius: 8px; border: 1px solid #ddd;">
                    <div style="display: flex; justify-content: space-between; align-items: center;">
                        <div>
                            <strong>文档可见性</strong>
                            <p style="margin-top: 4px; color: #888; font-size: 13px;">
                                ${docInfo.is_public ? '公开：团队所有人可见' : '私有：仅指定用户可见'}
                            </p>
                        </div>
                        <span class="badge ${docInfo.is_public ? 'badge-public' : 'badge-private'}">
                            ${docInfo.is_public ? '公开' : '私有'}
                        </span>
                    </div>
                </div>

                <div style="margin-bottom: 20px;">
                    <h3 style="margin-bottom: 12px; color: #2c3e50;">添加协作者</h3>
                    <div style="display: flex; gap: 8px;">
                        <select id="user-select" class="form-group" style="flex: 1; margin-bottom: 0;">
                            <option value="">选择用户...</option>
                            ${availableUsers.map(u => `<option value="${u.id}">${u.username}</option>`).join('')}
                        </select>
                        <select id="perm-select" class="form-group" style="width: 120px; margin-bottom: 0;">
                            <option value="0">只读</option>
                            <option value="1">可编辑</option>
                        </select>
                        <button class="btn btn-primary" id="btn-add-perm">添加</button>
                    </div>
                </div>

                <h3 style="margin-bottom: 12px; color: #2c3e50;">协作者列表</h3>
                ${this.permissions.length === 0 ? `
                    <div class="empty-state" style="padding: 30px;">
                        <p>还没有添加协作者</p>
                    </div>
                ` : this.permissions.map(p => `
                    <div class="permission-item">
                        <div>
                            <strong>${p.username}</strong>
                            <span class="badge ${p.can_write ? 'badge-public' : ''}" style="margin-left: 8px;">
                                ${p.can_write ? '可编辑' : '只读'}
                            </span>
                        </div>
                        <div class="permission-actions">
                            <select class="form-group update-perm" data-id="${p.user_id}" style="margin-bottom: 0; width: 100px; padding: 6px;">
                                <option value="0" ${!p.can_write ? 'selected' : ''}>只读</option>
                                <option value="1" ${p.can_write ? 'selected' : ''}>可编辑</option>
                            </select>
                            <button class="btn btn-sm btn-danger remove-perm" data-id="${p.user_id}">移除</button>
                        </div>
                    </div>
                `).join('')}
            </div>
        `;
    },

    bindPermissionEvents() {
        const addBtn = document.getElementById('btn-add-perm');
        if (addBtn) {
            addBtn.addEventListener('click', async () => {
                const userId = parseInt(document.getElementById('user-select').value);
                const canWrite = parseInt(document.getElementById('perm-select').value) === 1;
                if (!userId) return;
                try {
                    await this.api(`/api/nodes/${this.currentDoc}/permissions`, 'PUT', { user_id: userId, can_write: canWrite });
                    await this.loadPermissions();
                    this.activeTab = 'permissions';
                    this.renderTabContent();
                    this.showToast('添加成功');
                } catch (e) {}
            });
        }

        document.querySelectorAll('.update-perm').forEach(select => {
            select.addEventListener('change', async () => {
                const userId = parseInt(select.dataset.id);
                const canWrite = parseInt(select.value) === 1;
                try {
                    await this.api(`/api/nodes/${this.currentDoc}/permissions`, 'PUT', { user_id: userId, can_write: canWrite });
                    this.showToast('权限已更新');
                } catch (e) {}
            });
        });

        document.querySelectorAll('.remove-perm').forEach(btn => {
            btn.addEventListener('click', async () => {
                if (!confirm('确定要移除此协作者吗？')) return;
                const userId = parseInt(btn.dataset.id);
                try {
                    await this.api(`/api/nodes/${this.currentDoc}/permissions`, 'POST', { user_id: userId });
                    await this.loadPermissions();
                    this.activeTab = 'permissions';
                    this.renderTabContent();
                    this.showToast('已移除');
                } catch (e) {}
            });
        });
    },

    showCreateModal(type) {
        const modal = document.createElement('div');
        modal.className = 'modal-overlay';
        modal.innerHTML = `
            <div class="modal">
                <h2>新建${type === 'folder' ? '文件夹' : '文档'}</h2>
                <div class="form-group">
                    <label>名称</label>
                    <input type="text" id="create-name" placeholder="请输入名称" autofocus>
                </div>
                <div class="form-group">
                    <label>
                        <input type="checkbox" id="create-public" checked> 设为公开
                    </label>
                </div>
                <div class="modal-actions">
                    <button class="btn btn-secondary" id="btn-cancel">取消</button>
                    <button class="btn btn-primary" id="btn-create">创建</button>
                </div>
            </div>
        `;
        document.body.appendChild(modal);

        modal.querySelector('#btn-cancel').addEventListener('click', () => modal.remove());
        modal.querySelector('#btn-create').addEventListener('click', async () => {
            const name = document.getElementById('create-name').value.trim();
            const isPublic = document.getElementById('create-public').checked;
            if (!name) {
                this.showToast('请输入名称', 'error');
                return;
            }
            try {
                const node = await this.api('/api/nodes', 'POST', {
                    name,
                    type,
                    parent_id: this.currentFolder,
                    is_public: isPublic
                });
                modal.remove();
                await this.loadAllNodes();
                if (type === 'doc') {
                    this.openDoc(node.id);
                } else {
                    this.loadNodes();
                }
                this.showToast('创建成功');
            } catch (e) {}
        });

        modal.addEventListener('click', (e) => {
            if (e.target === modal) modal.remove();
        });
    },

    showRenameModal() {
        const docInfo = this.nodes.find(n => n.id === this.currentDoc) || {};
        const modal = document.createElement('div');
        modal.className = 'modal-overlay';
        modal.innerHTML = `
            <div class="modal">
                <h2>重命名</h2>
                <div class="form-group">
                    <label>新名称</label>
                    <input type="text" id="rename-name" value="${this.escapeHtml(docInfo.name || '')}" autofocus>
                </div>
                <div class="modal-actions">
                    <button class="btn btn-secondary" id="btn-cancel">取消</button>
                    <button class="btn btn-primary" id="btn-rename-confirm">确定</button>
                </div>
            </div>
        `;
        document.body.appendChild(modal);

        modal.querySelector('#btn-cancel').addEventListener('click', () => modal.remove());
        modal.querySelector('#btn-rename-confirm').addEventListener('click', async () => {
            const name = document.getElementById('#rename-name').value.trim();
            const newName = document.getElementById('rename-name').value.trim();
            if (!newName) {
                this.showToast('请输入名称', 'error');
                return;
            }
            try {
                await this.api(`/api/nodes/${this.currentDoc}`, 'PUT', { name: newName });
                modal.remove();
                await this.loadAllNodes();
                this.renderEditor();
                this.showToast('重命名成功');
            } catch (e) {}
        });

        modal.addEventListener('click', (e) => {
            if (e.target === modal) modal.remove();
        });
    },

    async togglePublic() {
        const docInfo = this.nodes.find(n => n.id === this.currentDoc) || {};
        const newPublic = !docInfo.is_public;
        try {
            await this.api(`/api/nodes/${this.currentDoc}`, 'PUT', { is_public: newPublic });
            await this.loadAllNodes();
            this.renderEditor();
            this.showToast(newPublic ? '已设为公开' : '已设为私有');
        } catch (e) {}
    },

    async deleteNode() {
        if (!confirm('确定要删除这个文档吗？此操作不可撤销。')) return;
        try {
            await this.api(`/api/nodes/${this.currentDoc}`, 'DELETE');
            this.stopHeartbeat();
            this.currentDoc = null;
            await this.loadAllNodes();
            this.loadNodes();
            this.showToast('删除成功');
        } catch (e) {}
    }
};

document.addEventListener('DOMContentLoaded', () => App.init());

window.addEventListener('beforeunload', () => {
    App.stopHeartbeat();
});
