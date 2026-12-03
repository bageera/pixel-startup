import "./assetProbe";

// G36-C3: the dashboard ids are all present in the page markup; the non-null
// cast keeps classic-script call sites unchanged. ponytail: HTMLInputElement is
// the broadest id cast used here (value + classList + textContent all exist);
// narrow per-element types when C4+ splits views.
const $ = (id: string): HTMLInputElement => document.getElementById(id) as HTMLInputElement;

// G32 graceful degradation: resource-constrained devices drop animation/effects
const _nav = navigator as { hardwareConcurrency?: number; deviceMemory?: number };
if ((_nav.hardwareConcurrency && _nav.hardwareConcurrency <= 2) || (_nav.deviceMemory && _nav.deviceMemory <= 2))
  document.documentElement.classList.add('pixel-lite');
// CONFIG CONSTANTS  (Using map size from index)
const COLS = 20;
const ROWS = 25;
const NUM_CHARS = 6;
const MINIMAP_SCALE = 0.5; // (320/640)
const TILE_SIZE = 32;

const ROOM_COLORS = ['#3b82f6', '#ec4899', '#10b981', '#f59e0b', '#8b5cf6', '#06b6d4', '#eab308'];

// Default map if no save
let DEFAULT_COLLISION_MAP = [
    [1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1],
    [1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1],
    [1,0,0,0,0,0,1,1,1,1,1,1,1,1,0,0,0,0,0,1],
    [1,0,0,0,0,0,1,1,0,0,0,0,0,1,0,0,0,0,0,1],
    [1,0,0,0,0,0,1,0,3,1,1,3,0,1,0,0,0,0,0,1],
    [1,0,0,0,0,0,1,0,3,1,1,3,0,1,0,0,0,0,0,1],
    [1,0,0,0,0,0,1,0,3,1,1,3,0,1,0,0,0,0,0,1],
    [1,0,0,0,0,0,1,0,0,0,0,0,0,1,0,0,0,0,0,1],
    [1,1,1,1,1,1,1,1,1,2,1,1,1,1,1,1,1,1,1,1],
    [1,1,1,1,1,1,1,1,1,2,1,1,1,1,1,1,1,1,1,1],
    [1,0,0,0,0,0,0,0,0,0,0,0,0,0,1,0,0,0,0,1],
    [1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,1],
    [1,0,1,1,1,1,1,1,1,1,1,0,0,0,3,1,1,3,0,1],
    [1,0,0,3,0,0,3,0,0,3,0,0,1,0,0,0,0,0,0,1],
    [1,0,0,0,0,0,0,0,0,0,0,0,1,0,3,1,1,3,0,1],
    [1,0,0,0,1,1,1,1,0,0,1,0,1,0,0,0,0,0,0,1],
    [1,0,0,3,0,0,3,0,0,3,0,0,1,0,1,0,0,0,0,1],
    [1,0,0,0,0,0,0,0,0,0,0,0,1,1,1,1,2,1,1,1],
    [1,1,1,1,1,1,1,1,1,1,0,0,1,1,1,1,2,1,1,1],
    [1,1,1,1,1,1,1,1,1,1,0,0,1,0,0,0,0,0,0,1],
    [1,0,0,0,0,0,0,0,0,0,0,0,1,0,0,0,0,0,0,1],
    [1,0,0,0,1,1,1,1,0,0,0,0,1,0,1,1,1,0,0,1],
    [1,0,0,0,0,0,0,0,0,0,0,0,1,0,0,3,0,0,0,1],
    [1,0,1,1,0,0,0,0,0,0,0,0,0,1,0,0,0,1,1,1],
    [1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1]
];

// DATAS
interface CharRow { id: number; name: string; x: number | null; y: number | null; role: string; room: string; personality: string; visible: boolean; }
let charConfig: CharRow[] = [];
let collisionMap: number[][] = [];
let aiRooms: { id: number; name: string; color: string; tiles: { x: number; y: number }[]; x?: number; y?: number }[] = [];

let selectedCharId: number | null = null;

// Editor State
let currentBrushType = 'terrain'; // 'terrain' or 'room'
let currentTerrainValue: number | null = 1;      // 0,1,2,3
let activeRoomId: number | null = null;          // which room we are painting
let isMouseDown = false;

// AUTH — dashboard shares the office admin session (pixel_session cookie);
// C6a: the node-era dual-path fallback is retired — every office route is
// python-native on its /api/v1 path (the /api root twins still serve the
// no-build fallback page), so the helper is a plain JSON fetch now.
async function fetchApi(method: string, path: string, payloadBody?: unknown) {
    return fetch(path, {
        method,
        headers: payloadBody !== undefined ? { 'Content-Type': 'application/json' } : undefined,
        body: payloadBody !== undefined ? JSON.stringify(payloadBody) : undefined
    });
}

// /api/auth/check is server truth: valid session → straight in, else login.
async function initApp() {
    try {
        const r = await fetchApi('GET', '/api/v1/auth/check');
        if (r.ok) {
            await showDashboard();  // C6b: server truth only — the cookie IS the session
            return;
        }
    } catch (e) {
        console.error('Session check failed', e); // fall through to login
    }
    $('loginScreen').classList.remove('hidden');
}

async function checkLogin() {
    const pass = $('passwordInput').value;
    try {
        const response = await fetch('/api/auth/login', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ password: pass })
        });
        if (response.ok) {
            const result = await response.json();
            if (result.success) {
                $('loginError').classList.add('hidden');
                $('loginScreen').classList.add('hidden');
                await showDashboard();
                return;
            }
        }
    } catch (error) {
        console.error('Error verifying password', error);
    }
    $('loginError').classList.remove('hidden');
}

async function logout() {
    try {
        await fetch('/api/v1/auth/logout', { method: 'POST' });  // expire the real cookie
    } catch (e) { /* origin unreachable: reload still drops to the login screen */ }
    location.reload();
}

function switchTab(t: string) {
    const vChars = $('viewChars');
    const vMap = $('viewMap');
    const bChars = $('tabBtnChars');
    const bMap = $('tabBtnMap');

    // Hide all views
    vChars.classList.add('hidden');
    vMap.classList.add('hidden');
    $('viewLiving').classList.add('hidden');
    $('viewScene').classList.add('hidden');
    
    // Reset all buttons
    bChars.className = "py-3 px-2 text-sm font-bold tab-inactive flex items-center gap-2 transition-colors";
    bMap.className = "py-3 px-2 text-sm font-bold tab-inactive flex items-center gap-2 transition-colors";

    if(t === 'chars') {
        vChars.classList.remove('hidden');
        bChars.className = "py-3 px-2 text-sm font-bold tab-active flex items-center gap-2 transition-colors";
    } else if (t === 'map') {
        vMap.classList.remove('hidden');
        bMap.className = "py-3 px-2 text-sm font-bold tab-active flex items-center gap-2 transition-colors";
        renderGrid();
    } else if (t === 'living') {
        // G30-E: lazy — assets and data only load when the view opens
        const vLiving = $('viewLiving');
        vLiving.classList.remove('hidden');
        $('tabBtnLiving').className = "py-3 px-2 text-sm font-bold tab-active flex items-center gap-2 transition-colors";
        openLivingView();
    } else if (t === 'scene') {
        // G32-C: bounded scene — server manifest is the only data source
        const vScene = $('viewScene');
        vScene.classList.remove('hidden');
        $('tabBtnScene').className = "py-3 px-2 text-sm font-bold tab-active flex items-center gap-2 transition-colors";
        openSceneView();
    }
}

// === G30: Living Startup mind map (deterministic, no model calls) ======
const G30_ICON = 'assets/health/%s.png';
const G30_STATE_LABEL: Record<string, string> = { 'seed': 'Seed', 'growing': 'Growing', 'stable': 'Stable', 'thriving': 'Thriving', 'needs-attention': 'Needs attention', 'withering': 'Withering', 'blocked': 'Blocked', 'waiting-external': 'Waiting external', 'dormant': 'Dormant', 'recovering': 'Recovering', 'completed': 'Completed', 'archived': 'Archived', 'unknown': 'Unknown' };
interface GraphNode { id: string; title: string; kind: string; parent_id?: string; status?: string; verified?: boolean; due_at?: string; cadence?: string; views?: { state?: string; explanation?: string; outcome?: string; progress?: number } | null; }
interface GraphEdge { from_id: string; to_id: string; kind: string; }
let G30: { loaded: boolean; etag: string | null; nodes: GraphNode[]; edges: GraphEdge[]; collapsed: Set<string>; pos: Record<string, { x: number; y: number }>; selected: string | null; policy?: string } = { loaded: false, etag: null, nodes: [], edges: [], collapsed: new Set(JSON.parse(localStorage.getItem('pixel_graph_collapsed') || '[]')), pos: JSON.parse(localStorage.getItem('pixel_graph_pos') || '{}'), selected: null };

// === G32-C: bounded office scene (server manifest, no canvas, no timers)
let SCENE: { etag: string | null } = { etag: null };

async function openSceneView() { await loadScene(); }

async function loadScene(force?: boolean) {
    const root = $('sceneRoot');
    try {
        // same ETag/304 discipline as the graph — unchanged scene costs nothing
        if (force) SCENE.etag = null;
        const r = await fetch('/api/v1/scene?scope=company', SCENE.etag ? { headers: { 'If-None-Match': SCENE.etag } } : {});
        if (r.status === 304) return;
        if (!r.ok) throw new Error('scene unavailable');
        SCENE.etag = r.headers.get('ETag');
        const m = await r.json();
        const stateColor: Record<string, string> = { 'seed': '#8d6e63', 'growing': '#7cb342', 'stable': '#f59e0b', 'thriving': '#66bb6a', 'needs-attention': '#ffb300', 'withering': '#bf360c', 'blocked': '#9575cd', 'waiting-external': '#26c6da', 'dormant': '#78909c', 'recovering': '#ffe0b2', 'completed': '#2e7d32', 'archived': '#616161', 'unknown': '#9e9e9e' };
        const esc2 = (s: unknown): string => String(s).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' } as Record<string, string>)[c]);
        const chips: any[] = [];
        for (const c of (m.components || []) as { ref: string; type: string; x: number; y: number; health?: string; attention?: string; outcomes?: number; label: string }[]) {
            // G31-G contract: components without ref are aggregates; unknown
            // types are skipped client-side (schema registry rules)
            if (!c.ref || !m.types || !m.types.includes(c.type)) continue;
            const w = c.type === 'station' || c.type === 'decision' ? 180 : 120;
            const h = 34;
            const col = stateColor[c.health as string] || '#9e9e9e';
            const att = c.attention && c.attention !== 'unknown' ? ' ⚑' : '';
            // G32-C: chips are clickable — CHO navigation org → project → evidence
            chips.push(
                `<g class="scene-chip" data-ref="${esc2(c.ref)}" style="cursor:pointer;">` +
                `<rect x="${c.x}" y="${c.y}" width="${w}" height="${h}" rx="6" fill="#111827" stroke="${col}" stroke-width="1.5"></rect>` +
                `<text x="${c.x + 8}" y="${c.y + 14}" font-size="7" fill="#94a3b8">${esc2(c.type)}</text>` +
                `<text x="${c.x + 8}" y="${c.y + 27}" font-size="10" fill="${col}">${esc2(String(c.label).slice(0, 22))}${att}</text>` +
                (typeof c.outcomes === 'number' ? `<text x="${c.x + w - 4}" y="${c.y + 27}" font-size="9" fill="#64748b" text-anchor="end">◆${c.outcomes}</text>` : '') +
                `</g>`
            );
        }
        $('sceneMeta').textContent =
            `scene ${m.schema_version} · ${m.policy} · ${m.theme} · rev ${m.scene_revision} · ${(m.components || []).length} components`;
        root.innerHTML = chips.join('');
        root.onclick = (ev) => {
            // delegation: one listener, no re-subscription churn on redraw
            const t = (ev.target as Element | null)?.closest('g.scene-chip');
            const ref2 = t && (t as HTMLElement).dataset.ref;
            if (ref2) openSceneNode(ref2);
        };
    } catch (e) {
        root.innerHTML = '<text x="20" y="20" fill="#94a3b8" font-size="12">scene manifest unavailable (backend offline?)</text>';
    }
}

/* G32-C navigation: organization → project → task evidence. Reuses the
 * cached graph read (same ETag/304 path as the Living view). */
async function openSceneNode(ref: string) {
    const box = $('sceneDetail');
    box.style.display = '';
    const esc2 = (s: unknown): string => String(s).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' } as Record<string, string>)[c]);
    try {
        await loadGraph(); // cached; 304 short-circuits
        const label = (t: string) => G30_STATE_LABEL[t] || t;
        const stack = [{ id: ref, depth: 0 }];
        const lines: string[] = [];
        const edgesSeen = new Set();
        while (stack.length) {
            const next = stack.shift();
            if (!next) continue;
            const { id, depth } = next;
            const n = G30.nodes.find((x) => x.id === id);
            if (!n) continue;
            const v = n.views || {};
            // evidence: outcome records linked from completed children
            const done = G30.nodes.filter((x) => x.parent_id === id && (x.status === 'done' || x.verified));
            const evidence = G30.edges
                .filter((e) => (e.kind === 'evidence' && (e.from_id === id || done.some((d) => d.id === e.from_id))) && !edgesSeen.has(e.from_id + '|' + e.to_id))
                .map((e: GraphEdge) => G30.nodes.find((x: GraphNode) => x.id === e.to_id))
                .filter((o): o is GraphNode => Boolean(o));
            evidence.forEach((o) => edgesSeen.add(o.id));
            const indent = '&nbsp;'.repeat(depth * 4);
            const link = depth < 3
                ? `<span class="scene-node" data-id="${id}" style="cursor:pointer;text-decoration:underline dotted;">${esc2(n.title)}</span>`
                : esc2(n.title);
            lines.push(
                `${indent}<span style="color:#7cb342">${esc2(n.kind)}</span> ${link}` +
                ` <span style="color:#64748b">· ${esc2(label(v.state || 'growing'))}` +
                ` · outcome ${esc2(v.outcome || 'unknown')}` +
                (typeof v.progress === 'number' ? ` · ${Math.round(v.progress * 100)}%` : '') + '</span>'
            );
            for (const o of evidence) {
                lines.push(`${indent}&nbsp;&nbsp;↳ <span style="color:#66bb6a">evidence:</span> ${esc2(o.title)} <span style="color:#64748b">(${esc2(o.kind)})</span>`);
            }
            const kids = G30.nodes.filter((x) => x.parent_id === id).sort((a, b) => a.id.localeCompare(b.id));
            for (const k of kids.reverse()) stack.unshift({ id: k.id, depth: depth + 1 });
        }
        box.innerHTML = lines.slice(0, 24).join('<br>') ||
            `<span style="color:#94a3b8">${esc2(ref)} — not present in the current scope graph</span>`;
        box.onclick = (ev) => {
            const n2 = (ev.target as Element | null)?.closest('.scene-node');
            const id2 = n2 && (n2 as HTMLElement).dataset.id;
            if (id2) openSceneNode(id2);
        };
    } catch (e) {
        box.innerHTML = '<span style="color:#f87171">graph read failed — drill-down unavailable</span>';
    }
}

async function openLivingView() {
    if (!G30.loaded) { await loadGraph(); buildGraphInteractions(); }
    else { await loadGraph(); }
}

async function loadGraph(notify?: boolean) {
    try {
        // G32 network: If-None-Match — unchanged state costs a 304, no re-render
        const r = await fetch('/api/v1/graph?scope=company', { headers: G30.etag ? { 'If-None-Match': G30.etag } : {} });
        if (r.status === 304) return;
        if (!r.ok) throw new Error('graph unavailable');
        const etag = r.headers.get('ETag');
        const j = await r.json();
        G30.etag = etag;
        G30.nodes = j.nodes || [];
        G30.edges = j.edges || [];
        G30.policy = j.policy || 'focused';
        $('livingPolicy').textContent = 'CHO policy: ' + G30.policy + ' · ' + (G30.policy === 'curious' ? 'idea discovery' : G30.policy === 'driven' ? 'outcomes & bottlenecks' : 'projects & execution');
        G30.loaded = true;
        renderGraph();
    } catch (e) {
        $('graphRoot').innerHTML = '<text x="0" y="0" fill="#94a3b8" font-size="12">python graph unavailable (backend offline?)</text>';
    }
}

function g30Children(id: string) { return G30.nodes.filter(n => n.parent_id === id && !G30.collapsed.has(n.parent_id)); }
function g30ById(id: string) { return G30.nodes.find(n => n.id === id); }

// deterministic layout: roots in a column, children fan out by tier
function g30Layout() {
    const roots = G30.nodes.filter(n => !n.parent_id);
    const pos: Record<string, { x: number; y: number }> = {}; let x = 0;
    const walk = (n: GraphNode, depth: number, col: number) => {
        const kids = g30Children(n.id);
        pos[n.id] = { x: col * 170 + 40, y: depth * 90 + 40 };
        let span = kids.length, kcol = col - (span - 1) / 2;
        kids.forEach(k => { walk(k, depth + 1, pos[n.id] && span > 1 ? Math.round(kcol + kids.indexOf(k) * 1) : col); });
    };
    roots.forEach((r, i) => walk(r, 0, i * (2 + Math.max(0, g30Children(r.id).length))));
    // drag overrides
    for (const [id, p] of Object.entries(G30.pos)) if (pos[id]) pos[id] = p;
    return pos;
}

function renderGraph() {
    const root = $('graphRoot');
    const pos = g30Layout();
    const esc = (s: unknown): string => String(s).replace(/[&<>\"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '\"': '&quot;' } as Record<string, string>)[c]);
    const stateColor: Record<string, string> = { 'seed': '#8d6e63', 'growing': '#7cb342', 'stable': '#f59e0b', 'thriving': '#66bb6a', 'needs-attention': '#ffb300', 'withering': '#bf360c', 'blocked': '#9575cd', 'waiting-external': '#26c6da', 'dormant': '#78909c', 'recovering': '#ffe0b2', 'completed': '#2e7d32', 'archived': '#616161', 'unknown': '#9e9e9e' };
    let edgesSvg = '', nodesSvg = '';
    for (const e of G30.edges) {
        const a = pos[e.from_id], b = pos[e.to_id];
        if (!a || !b) continue;
        const dash = e.kind === 'depends_on' ? 'stroke-dasharray="4 3"' : '';
        const color = e.kind === 'depends_on' ? '#ffb300' : '#475569';
        edgesSvg += `<line x1="${a.x + 16}" y1="${a.y + 16}" x2="${b.x + 16}" y2="${b.y + 16}" stroke="${color}" ${dash} stroke-width="1.5" opacity="0.9"><title>${esc(e.kind)}</title></line>`;
    }
    for (const n of G30.nodes) {
        const p = pos[n.id]; if (!p) continue;
        const v = n.views || { state: 'growing', explanation: '' };
        const isCollapsed = G30.collapsed.has(n.id);
        const hasKids = G30.nodes.some(k => k.parent_id === n.id);
        nodesSvg += `<g transform="translate(${p.x},${p.y})" style="cursor:pointer" data-act="selectGraphNode" data-id="${esc(n.id)}">
            <rect x="0" y="0" width="170" height="34" rx="6" fill="#111827" stroke="${stateColor[v.state as string]}" stroke-width="1.5"></rect>
            <image href="${G30_ICON.replace('%s', v.state as string)}" x="3" y="9" width="16" height="16"></image>
            <text x="24" y="14" font-size="10" fill="#cbd5e1">${esc(n.title.slice(0, 20))}</text>
            <text x="24" y="26" font-size="8" fill="${stateColor[v.state as string]}">${esc(G30_STATE_LABEL[v.state as string])}${n.views && n.views.progress != null ? ' · ' + Math.round((v.progress as number) * 100) + '%' : ''}</text>
            ${hasKids ? `<text x="158" y="14" font-size="10" fill="#94a3b8" style="pointer-events:all;cursor:pointer" data-act="toggleBranch" data-id="${esc(n.id)}">${isCollapsed ? '▸' : '▾'}</text>` : ''}
        </g>`;
    }
    root.innerHTML = edgesSvg + nodesSvg;
    // detail panel + stalled list
    const stalled = G30.nodes.filter(n => n.views && ['withering', 'needs-attention', 'blocked'].includes(n.views.state as string));
    $('livingStalled').innerHTML = stalled.length
        ? stalled.map(n => `<div><span style="color:${n.views!.state === 'withering' ? '#ff8a65' : '#ffd54f'}">●</span> ${esc(n.title)} — <i>${esc((n.views!.explanation as string).slice(0, 80))}</i></div>`).join('')
        : '<span style="color:#7cb342">nothing stalled</span>';
    const selects = ['edgeFrom', 'edgeTo'].map(id => $(id));
    selects.forEach(s => { s.innerHTML = G30.nodes.filter(n => n.kind !== 'organization').map(n => `<option value="${esc(n.id)}">${esc(n.title)}</option>`).join(''); });
    if (G30.selected) selectGraphNode(G30.selected);
}

function toggleBranch(id: string) {
    if (G30.collapsed.has(id)) G30.collapsed.delete(id); else G30.collapsed.add(id);
    localStorage.setItem('pixel_graph_collapsed', JSON.stringify([...G30.collapsed]));
    renderGraph();
}

// G36-C3: module-level esc — pre-port, selectGraphNode referenced the
// renderGraph-local esc and threw ReferenceError on every node click; module
// scoping surfaced it, one shared helper serves every render path.
const esc = (s: unknown): string => String(s).replace(/[&<>"]+/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" } as Record<string, string>)[c]);

function selectGraphNode(id: string) {
    G30.selected = id;
    const n = g30ById(id); if (!n) return;
    const projects = G30.nodes.filter(k => k.parent_id === id);
    const deps = G30.edges.filter(e => e.from_id === id && e.kind === 'depends_on');
    const verified = projects.filter(p => p.views && (p.views.progress as number) >= 1).length;
    $('livingDetail').innerHTML = `
        <div class="font-bold text-sm mb-1">${esc(n.title)}</div>
        <div class="text-xs mb-1"><span style="color:#7cb342">state:</span> ${esc(G30_STATE_LABEL[(n.views || {}).state || 'growing'])}</div>
        <div class="text-xs text-slate-400 mb-2">${esc((n.views || {}).explanation || '')}</div>
        ${n.due_at ? `<div class="text-xs">due: ${esc(n.due_at)}${n.cadence ? ' · cadence ' + esc(n.cadence) : ''}</div>` : ''}
        <div class="text-xs mt-2 font-bold text-slate-400">${n.kind == 'organization' ? 'branches' : 'children'} (${projects.length})${verified ? ' · ' + verified + ' fully verified' : ''}</div>
        ${projects.map(k => `<div class="text-xs" style="cursor:pointer" data-act="selectGraphNode" data-id="${esc(k.id)}">• ${esc(k.title)} <span style="color:#94a3b8">${esc((k.views || {}).state || '')}</span></div>`).join('') || '<div class="text-xs text-slate-500">none yet</div>'}
        <div class="text-xs mt-2 font-bold text-slate-400">dependencies</div>
        ${deps.map(e => { const t = g30ById(e.to_id); return `<div class="text-xs">⚠ ${esc(t ? t.title : e.to_id)}</div>`; }).join('') || '<div class="text-xs text-slate-500">none</div>'}`;
}

async function plantIdea() {
    const title = $('newIdeaTitle').value.trim();
    if (!title) return;
    // G36-C3 fixed a pre-port bug where these calls passed the payload in the
    // then-legacy argument; since C6a the payload simply rides payloadBody:
        // POST body was never sent (plant seed / edge link silently no-oped); the
        // v1 path is repeated as the legacy arg so the body rides payloadBody.
        await fetchApi('POST', '/api/v1/graph/nodes', { kind: 'idea', title });
    $('newIdeaTitle').value = '';
    await loadGraph();
}

async function connectNodes() {
    const from = $('edgeFrom').value;
    const to = $('edgeTo').value;
    const kind = $('edgeKind').value;
    if (from === to) return;
    await fetchApi('POST', '/api/v1/graph/edges', { from_id: from, to_id: to, kind });
    await loadGraph();
}

function buildGraphInteractions() {
    const vp = $('graphViewport');
    const root = $('graphRoot');
    let pan: { x: number; y: number } | null = null, tx = 80, ty = 60, scale = 1;
    const apply = () => root.setAttribute('transform', `translate(${tx},${ty}) scale(${scale})`);
    vp.addEventListener('pointerdown', (e) => { if ((e.target as Element).closest('g[transform]')) return; pan = { x: e.clientX - tx, y: e.clientY - ty }; vp.style.cursor = 'grabbing'; });
    window.addEventListener('pointermove', (e) => { if (!pan) return; tx = e.clientX - pan.x; ty = e.clientY - pan.y; apply(); });
    window.addEventListener('pointerup', () => { pan = null; vp.style.cursor = 'grab'; });
    vp.addEventListener('wheel', (e) => { e.preventDefault(); scale = Math.min(2.5, Math.max(0.4, scale * (e.deltaY < 0 ? 1.1 : 0.9))); apply(); }, { passive: false });
    apply();
}

// === G25 backend ops strip: api/v1 services + office roster (honest offline) ===
async function loadBackendOps() {
    const body = $('backendStripBody');
    if (!body) return;
    const esc2 = (s: unknown): string => String(s).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' } as Record<string, string>)[c]);
    try {
        const [svcRes, stateRes] = await Promise.all([
            fetch('/api/v1/health/services'),
            fetch('/api/v1/office/state').then(r => r.ok ? r.json() : null).catch(() => null)
        ]);
        if (!svcRes.ok) throw new Error('services http ' + svcRes.status);
        const svc = await svcRes.json();
        // G28: user-facing integration buckets over the same registry rows
        const GROUPS = {
            Email: ['email', 'freshrss'],
            Communication: ['mattermost', 'litellm'],
            'Memory & Storage': ['chromadb', 'minio', 'pixel_startup_sqlite'],
        };
        const byId = Object.fromEntries((svc.services || []).map((s: { id: string }) => [s.id, s]));
        const stateColor: Record<string, string> = { active: 'var(--ok)', qualified: 'var(--accent)', candidate: 'var(--warn)', registered: 'var(--text-dim)' };
        const cell = (s: { id: string; state: string; connected: boolean; configured: boolean; observed: string | null }) =>
            `<span class="svc" title="${esc2(s.state)} · observed: ${esc2(String(s.observed !== null))}"><span class="dot" style="color:${s.connected ? stateColor[s.state] || 'var(--accent)' : 'var(--bad)'};background:currentColor;"></span>${esc2(s.id)}${s.configured ? '' : ' <i style="opacity:.6;">offline</i>'}</span>`;
        let html = '';
        for (const [label, ids] of Object.entries(GROUPS)) {
            html += `<span style="color:var(--text-dim);font-size:11px;align-self:center;">${esc2(label)}:</span> `
                + ids.map((id) => byId[id] ? cell(byId[id]) : '').join('');
        }
        const rest = (svc.services || []).filter((s: { id: string }) => !Object.values(GROUPS).flat().includes(s.id)).map(cell).join('');
        const roster = stateRes && stateRes.employees
            ? ` <span class="svc" title="office roster (observed)">👥 ${stateRes.employees.length} in roster</span>` : '';
        body.innerHTML = html + rest + roster;
    } catch (e) {
        body.innerHTML = '<span class="svc" style="color:var(--warn);">● python backend (api/v1) not reachable from this origin — office/compat APIs live</span>';
    }
}

// === Chief of Staff: harness + allowed communication channels (G33, owner) ===
let _chiefAllowed: string[] = [];
async function loadChiefPanel() {
    const body = $('chiefPanelBody');
    if (!body) return;
    try {
        const r = await fetch('/api/v1/chief/channels');
        if (r.status === 401) { body.textContent = 'owner session required to edit'; return; }
        if (!r.ok) throw new Error('http ' + r.status);
        const data = await r.json();
        _chiefAllowed = data.allowed || [];
        const harness = data.chief_harness || 'Director (nav only)';
        const rows = ([['office', 'office chat (always)', null, true]]
            .concat([['mattermost', 'Mattermost (internal)', data.configured && data.configured.mattermost, false],
                     ['email', 'Email (external, owner-approval send)', data.configured && data.configured.email, false]]) as [string, string, boolean | null | undefined, boolean][]);
        body.innerHTML =
            `<b style="color:var(--text);">${harness}</b> communicates in: ` +
            rows.map(([id, label, configured, fixed]) =>
                `<label style="margin-right:10px;cursor:${fixed ? 'default' : 'pointer'};" title="${fixed ? 'the office chat itself' : (configured ? 'configured — live delivery possible' : 'selected but NOT configured (no live creds yet — honest offline)')}">` +
                `<input type="checkbox" data-chief-channel="${id}" ${fixed ? 'checked disabled' : (_chiefAllowed.includes(id) ? 'checked' : '')} style="vertical-align:middle;"> ${label}` +
                (configured === false ? ' <i style="opacity:.6;">(not configured)</i>' : '') +
                `</label>`).join('') +
            `<button id="chiefChannelsSave" class="bg-slate-700 hover:bg-slate-600 text-slate-100 text-xs font-bold py-0.5 px-2 rounded">Save</button> <span id="chiefMsg" style="color:var(--ok);"></span>` +
            `<span style="border-left:1px solid #26263a; padding-left:10px;">Office grows with the org: ` +
            `<select id="chiefThemeSel" class="bg-slate-900 border border-slate-600 rounded text-xs p-0.5 text-slate-200" title="Office of Requirement theme — same organization, different interpretation">
                <option value="garage">Garage (bench rows)</option>
                <option value="subbasement">Sub-basement (consoles)</option>
                <option value="firehouse">Firehouse (equipment bays)</option>
            </select> ` +
            `<button id="officeApplyBtn" class="bg-green-700 hover:bg-green-600 text-white text-xs font-bold py-0.5 px-2 rounded" title="Materialize the office from the current organization (assigned workers only — existence never mints furniture). One structural change = one regeneration, never per-frame.">Grow office</button> ` +
            `<span id="officeMsg" style="color:var(--ok);"></span></span>`;
        $('chiefChannelsSave').onclick = saveChiefChannels;
        const themeSel = $('chiefThemeSel');
        try {
            const cfg = await (await fetch('/api/config')).json();
            themeSel.value = (cfg.startup || {}).office_theme || 'garage';
        } catch (e) {}
        themeSel.addEventListener('change', async () => {
            const t = await fetch('/api/v1/office/layout/theme', {
                method: 'POST', headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ theme: themeSel.value })
            });
            const o = $('officeMsg');
            if (t.ok) { o.textContent = 'theme saved — press Grow office to materialize'; }
            else { o.style.color = 'var(--bad)'; o.textContent = 'theme rejected'; }
        });
        $('officeApplyBtn').onclick = async () => {
            const o = $('officeMsg');
            try {
                const r = await fetch('/api/v1/office/layout/apply', { method: 'POST' });
                if (!r.ok) throw new Error('http ' + r.status);
                const data = await r.json();
                o.textContent = `materialized: ${data.rooms.length} rooms · stage ${data.stage} · ${data.environment}`;
                setTimeout(() => { o.textContent = ''; }, 4000);
            } catch (e) {
                o.style.color = 'var(--bad)';
                o.textContent = 'grow failed (' + e.message + ')';
            }
        };
        $('chiefChannelsSave').onclick = saveChiefChannels;
        // G36-3: assign a worker to a harness (CHO action; re-onboarding the
        // same employee_id reassigns/moves it — onboard is an upsert).
        const assignBar = document.createElement('span');
        assignBar.style.cssText = 'border-left:1px solid #26263a; padding-left:10px; display:flex; gap:4px; align-items:center; flex-wrap:wrap;';
        assignBar.innerHTML =
            `<input id="assignEmpId" class="bg-slate-900 border border-slate-600 rounded text-xs p-0.5 text-slate-200" placeholder="worker id…" style="width:110px;"> ` +
            `<input id="assignEmpName" class="bg-slate-900 border border-slate-600 rounded text-xs p-0.5 text-slate-200" placeholder="name…" style="width:100px;"> ` +
            `<select id="assignHarness" class="bg-slate-900 border border-slate-600 rounded text-xs p-0.5 text-slate-200">
                <option value="openclaw">openclaw</option><option value="hermes">hermes</option>
            </select> ` +
            `<button id="assignBtn" class="bg-blue-700 hover:bg-blue-600 text-white text-xs font-bold py-0.5 px-2 rounded" title="Register + bind + verify this worker to the harness (POST /api/v1/office/onboard). Same worker id = move to the chosen harness. Grants: delegate task + email read.">Assign →</button> ` +
            `<button id="assignRefresh" class="bg-slate-700 hover:bg-slate-600 text-slate-100 text-xs font-bold py-0.5 px-2 rounded" title="Refresh roster + tasks">↻</button> ` +
            `<span id="tasksStrip" style="color:var(--text);">tasks: …</span>` +
            `<span id="assignMsg" style="color:var(--ok);"></span>`;
        body.appendChild(assignBar);
        // G36-4: delegate a task to a bound worker (owner session; the task
        // row persists BEFORE dispatch and dispatch is audited + honest).
        const delegateBar = document.createElement('span');
        delegateBar.style.cssText = 'display:flex; gap:4px; align-items:center; flex-wrap:wrap; width:100%;';
        delegateBar.innerHTML =
            `<select id="delegateTarget" class="bg-slate-900 border border-slate-600 rounded text-xs p-0.5 text-slate-200" title="Verified-bound worker"><option value="">worker…</option></select> ` +
            `<input id="delegateObjective" class="bg-slate-900 border border-slate-600 rounded text-xs p-0.5 text-slate-200" placeholder="objective…" style="width:240px;"> ` +
            `<label class="text-xs" style="color:var(--text);cursor:pointer;"><input type="checkbox" id="delegatePlan" style="vertical-align:middle;"> plan review</label> ` +
            `<button id="delegateBtn" class="bg-purple-700 hover:bg-purple-600 text-white text-xs font-bold py-0.5 px-2 rounded" title="POST /api/v1/capabilities/execute delegate.<harness>.task — row persisted before dispatch; openclaw executes via chat-completions, hermes cancels honestly (B5).">Dispatch</button> ` +
            `<span id="delegateMsg" style="color:var(--ok);"></span>`;
        body.appendChild(delegateBar);
        $('delegateBtn').onclick = delegateTask;
        $('assignBtn').onclick = assignAgent;
        $('assignRefresh').onclick = refreshTasksStrip;
        refreshTasksStrip();
    } catch (e) {
        body.textContent = 'chief channels unavailable (' + e.message + ')';
    }
}
async function refreshTasksStrip() {
    const strip = $('tasksStrip');
    const targetSel = $('delegateTarget');
    if (!strip) return;
    try {
        const s = await (await fetch('/api/v1/office/state')).json();
        const t = s.tasks || {};
        const counts = t.counts || {};
        const active = (t.active || []).slice(0, 5)
            .map((t: { task_id: string; status: string; employee_id?: string }) => `${t.task_id}:${t.status}${t.employee_id ? '→' + t.employee_id : ''}`);
        // G35-A R2: outstanding organizational work (incl. blocked, with reason)
        const org = (t.organizational || []).slice(0, 5)
            .map((t: { task_id: string; status: string; blocker?: string }) => `${t.task_id}:${t.status}${t.blocker ? ' (' + t.blocker + ')' : ''}`);
        strip.innerHTML = `tasks: ` +
            Object.entries(counts).map(([k, n]) => `${k} ${n}`).join(' · ') +
            (org.length ? ` <span style="color:var(--warn,#c8a24a);">| ${org.join(' · ')}</span>` : '') +
            (active.length ? ` <span style="color:var(--text-dim);">| ${active.join(' · ')}</span>` : '');
        if (targetSel) {
            const cur = targetSel.value;
            const workers = (s.employees || []).filter((e: { binding_verified: boolean; binding_id: string }) => e.binding_verified && e.binding_id)
                .map((e: { employee_id: string; binding_id: string; display_name: string; harness: string }) => `<option value="${e.employee_id}" data-binding="${e.binding_id}">${e.display_name} (${e.harness})</option>`);
            targetSel.innerHTML = '<option value="">worker…</option>' + workers.join('');
            targetSel.value = cur;
        }
    } catch (e) { strip.textContent = 'tasks: (unavailable)'; }
}
async function delegateTask() {
    const msg = $('delegateMsg');
    msg.textContent = '';
    const target = $('delegateTarget').value;
    const objective = $('delegateObjective').value.trim();
    if (!target || !objective) { msg.style.color = 'var(--bad)'; msg.textContent = 'worker + objective required'; return; }
    const opt = document.querySelector(`#delegateTarget option[value="${target}"]`);
    const bindingId = opt && (opt as HTMLOptionElement).dataset.binding;
    const harness = opt && ((opt.textContent as string).match(/\((\w+)\)$/) || [])[1];
    if (!bindingId || !harness) { msg.style.color = 'var(--bad)'; msg.textContent = 'worker is not dispatchable'; return; }
    const body = {
        binding_id: bindingId,
        capability: `delegate.${harness}.task`,
        scope: 'company',
        request_key: 'ui-' + crypto.randomUUID(),
        payload: {
            target_employee_id: target,
            objective: objective,
            ...(($('delegatePlan').checked) ? { plan_required: true } : {}),
        },
    };
    try {
        const r = await fetch('/api/v1/capabilities/execute', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(body)
        });
        const data = await r.json();
        if (!r.ok) throw new Error((data.error && data.error.message) || ('http ' + r.status));
        msg.style.color = 'var(--ok)';
        msg.textContent = data.planning
            ? `held for plan review (${data.approval_request_id || data.task_id})`
            : (data.dispatched ? `dispatched ${data.task_id}` : `${data.task_id}: ${data.reason || 'not dispatched'}`);
        refreshTasksStrip();
        setTimeout(() => { msg.textContent = ''; }, 8000);
    } catch (e) {
        msg.style.color = 'var(--bad)';
        msg.textContent = 'dispatch failed (' + e.message + ')';
    }
}
async function assignAgent() {
    const msg = $('assignMsg');
    msg.textContent = '';
    const id = $('assignEmpId').value.trim();
    const name = $('assignEmpName').value.trim() || id;
    const harness = $('assignHarness').value;
    if (!id) { msg.style.color = 'var(--bad)'; msg.textContent = 'worker id required'; return; }
    try {
        const r = await fetch('/api/v1/office/onboard', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
                employee_id: id, display_name: name, harness: harness,
                native_agent_id: harness + '-' + id, harness_instance_id: 'inst-' + id,
                grants: ['delegate.' + harness + '.task', 'email.check', 'email.read'],
            })
        });
        if (!r.ok) throw new Error('http ' + r.status);
        const out = await r.json();
        msg.style.color = 'var(--ok)';
        msg.textContent = `assigned ${out.employee.employee_id} → ${out.employee.harness} (binding verified)`;
        refreshTasksStrip();
        setTimeout(() => { msg.textContent = ''; }, 6000);
    } catch (e) {
        msg.style.color = 'var(--bad)';
        msg.textContent = 'assign failed (' + e.message + ')';
    }
}
async function saveChiefChannels() {
    const allowed = Array.from(document.querySelectorAll<HTMLInputElement>('input[data-chief-channel]:checked')).map(cb => cb.dataset.chiefChannel);
    const msg = $('chiefMsg');
    try {
        const r = await fetch('/api/v1/chief/channels', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ allowed })
        });
        if (!r.ok) throw new Error('http ' + r.status);
        msg.textContent = 'saved';
        setTimeout(loadChiefPanel, 1200);
    } catch (e) {
        msg.style.color = 'var(--bad)';
        msg.textContent = 'save failed (' + e.message + ')';
    }
}

async function showDashboard() {
    $('dashboardScreen').classList.remove('hidden');
    await loadAllData();
    initEnvironmentSelector(); // G22: env catalog + current selection
    loadMoveIn(); // G24: readiness + startup direction/goals
    loadBackendOps(); // G25: api/v1 services + roster strip
    loadChiefPanel(); // G33: chief harness + communication channels
    // Default select
    setMapBrush('terrain', 1); // Select Wall
    
    // Render all
    renderCharacters();
    renderMinimapMarkers();
    renderGrid();
    renderRoomsList();
    
}

// LOAD / SAVE from SERVER
// === G24 move-in readiness + startup direction/goals ===
async function loadMoveIn() {
    const box = $('moveInChecks');
    try {
        const [mvRes, cfgRes] = await Promise.all([
            fetchApi('GET', '/api/v1/move-in'),
            fetchApi('GET', '/api/v1/config')
        ]);
        const mv = mvRes.ok ? await mvRes.json() : null;
        const cfg = cfgRes.ok ? await cfgRes.json() : null;
        // version tag (same payload the office HUD uses)
        fetchApi('GET', '/api/v1/version').then(r => r.ok ? r.json() : null).then(v => {
            if (v) $('dpiVersion').textContent = '· ' + v.name + ' v' + v.version;
        }).catch(() => null);
        if (mv && box) {
            const rows = Object.entries(mv.checks as Record<string, { ok: boolean; detail?: string }>).map(([k, c]) =>
                `<div style="display:flex;gap:6px;"><span style="color:${c.ok ? '#4ade80' : '#f87171'};">${c.ok ? '✓' : '✗'}</span> ` +
                `<span style="color:#9ca3af;">${k}:</span> <span>${mv.ready ? 'ready to move in' : (c.detail || '')}</span></div>`
            ).join('');
            box.innerHTML = `<div style="font-size:11px;color:${mv.ready ? '#4ade80' : '#fbbf24'};margin-bottom:2px;">${mv.ready ? '✓ STARTUP READY TO MOVE IN' : '· NOT READY TO MOVE IN'}</div>` + rows;
        }
        if (cfg) {
            const startup = cfg.startup || {};
            $('startupDirection').value = startup.direction || '';
            $('startupGoals').value = (startup.goals || []).join(', ');
        }
    } catch (e) {
        if (box) box.innerHTML = '<span style="color:#f87171;">Move-in status unavailable</span>';
    }
}

async function saveStartup() {
    const status = $('moveInChecks');
    try {
        // Carry the full current config so this POST never resets agents/rooms
        const configRes = await fetchApi('GET', '/api/v1/config');
        const config = await configRes.json();
        config.startup = {
            direction: $('startupDirection').value.trim(),
            goals: $('startupGoals').value.split(',').map(g => g.trim()).filter(Boolean),
        };
        const res = await fetchApi('POST', '/api/v1/config', config);
        if (res.status === 401) {
            status.innerHTML = '<span style="color:#f87171;">Session expired — login again</span>';
            return;
        }
        await loadMoveIn(); // re-render honest checklist from the server
    } catch (e) {
        status.innerHTML = '<span style="color:#f87171;">Failed to save startup fields</span>';
    }
}

// === G22 environment selector ===
async function initEnvironmentSelector() {
    try {
        const [envRes, configRes] = await Promise.all([
            fetch('/api/environments'),
            fetch('/api/config')
        ]);
        const envs = envRes.ok ? await envRes.json() : [];
        const current = configRes.ok ? await configRes.json() : null;
        const select = $('envSelect');
        if (!select) return;
        select.innerHTML = '';
        for (const env of envs) {
            const option = document.createElement('option');
            option.value = env.id;
            option.textContent = env.is_default || env.default
                ? env.name + ' (default)' : env.name;
            select.appendChild(option);
        }
        if (current && current.environment) select.value = current.environment;
        $('envStatus').textContent =
            'Active: ' + ((current && current.environment) || 'continental');
    } catch (e) {
        const status = $('envStatus');
        if (status) status.textContent = 'Environment catalog unavailable';
    }
}

async function applyEnvironmentSelection() {
    const envId = $('envSelect').value;
    const status = $('envStatus');
    try {
        // Carry the full current config so this POST never resets agents/rooms
        const configRes = await fetchApi('GET', '/api/v1/config');
        const config = await configRes.json();
        const res = await fetchApi('POST', '/api/v1/config', { ...config, environment: envId });
        if (res.status === 401) {
            status.textContent = 'Session expired — login again';
            return;
        }
        const saved = await res.json();
        status.textContent = 'Environment set: ' + saved.config.environment;
    } catch (e) {
        status.textContent = 'Failed to save environment';
    }
}
// === G22 end ===

async function loadAllData() {
    // API URL (localStorage - personal)
    const savedAPI = localStorage.getItem('pixel_ollama_api_url');
    if (savedAPI) {
        const el = $('ollamaApiUrl');
        if (el) el.value = savedAPI;
    }

    try {
        // Load from server
        const [configRes, collisionRes, roomsRes] = await Promise.all([
            fetchApi('GET', '/api/v1/config').catch(() => null),
            fetchApi('GET', '/api/v1/collision').catch(() => null),
            fetchApi('GET', '/api/v1/rooms').catch(() => null)
        ]);

        // 1. Characters from server
        if (configRes && configRes.ok) {
            const config = await configRes.json();
            charConfig = config.agents.map((a: { id: number; name?: string; x?: number | null; y?: number | null; role?: string; room?: string; active?: boolean }) => ({
                id: a.id,
                name: a.name,
                x: a.x ? Math.floor(a.x / 32) : null,
                y: a.y ? Math.floor(a.y / 32) : null,
                role: a.role || '',
                room: a.room || '',
                personality: 'Worker',
                visible: a.active !== false
            }));
        } else {
            throw new Error('No server config');
        }

        // Ensure 6 chars
        while(charConfig.length < NUM_CHARS) {
            charConfig.push({ id: charConfig.length, name: `Character ${charConfig.length+1}`, x: null, y: null, role:'', room:'', personality:'Worker', visible:true });
        }

        // 2. Collision from server
        if (collisionRes && collisionRes.ok) {
            collisionMap = await collisionRes.json();
        } else {
            collisionMap = JSON.parse(JSON.stringify(DEFAULT_COLLISION_MAP));
        }

        // 3. Rooms from server
        if (roomsRes && roomsRes.ok) {
            const rooms = await (roomsRes.json() as Promise<{ id?: number; name: string; color?: string; tiles?: { x: number; y: number }[]; x?: number; y?: number }[]>);
            aiRooms = rooms.map(r => ({
                id: r.id || Date.now() + Math.random(),
                name: r.name,
                color: r.color || '#3b82f6',
                tiles: r.tiles || []
            }));
        } else {
            aiRooms = [];
        }

    } catch(e) {
        console.log('Using defaults:', e);
        charConfig = generateDefaultChars();
        collisionMap = JSON.parse(JSON.stringify(DEFAULT_COLLISION_MAP));
        aiRooms = [];
    }
}

async function saveToServer() {
    try {
        // Save config (agents)
        const agentsConfig = charConfig.map(c => ({
            id: c.id,
            name: c.name,
            role: c.role,
            room: c.room || '',
            color: c.id,
            x: c.x !== null ? c.x * 32 + 16 : 320,
            y: c.y !== null ? c.y * 32 + 16 : 400,
            state: 'idle',
            active: c.visible !== false
        }));

        await fetchApi('POST', '/api/v1/config', { agents: agentsConfig, rooms: aiRooms.map(r => ({ name: r.name, x: r.x || 0, y: r.y || 0 })) });

        // Save collision
        await fetchApi('POST', '/api/v1/collision', collisionMap);

        // Save rooms
        await fetchApi('POST', '/api/v1/rooms', aiRooms);

        console.log('Saved to server');
        return true;
    } catch(e) {
        console.error('Error saving to server:', e);
        return false;
    }
}

function generateDefaultChars() {
    const arr: CharRow[] = [];
    for(let i=0; i<NUM_CHARS; i++) arr.push({id:i, name:'Character '+(i+1), x:null, y:null, role:'', room:'', personality:'Worker', visible:true});
    return arr;
}

function saveApiKey() {
    const el = $('ollamaApiUrl');
    if (el) localStorage.setItem('pixel_ollama_api_url', el.value);
}

async function autoSave() {
    await saveToServer();
}

async function saveAllAndGoToApp() {
    await saveToServer();
    window.location.href = 'index.html';
}

function exportConfig() {
    autoSave();
    const config = {
        pixel_office_config: localStorage.getItem('pixel_office_config'),
        pixel_office_collision: localStorage.getItem('pixel_office_collision'),
        pixelOfficeRooms: localStorage.getItem('pixelOfficeRooms'),
        pixel_ollama_api_url: localStorage.getItem('pixel_ollama_api_url')
    };
    
    const dataStr = "data:text/json;charset=utf-8," + encodeURIComponent(JSON.stringify(config, null, 2));
    const downloadAnchorNode = document.createElement('a');
    downloadAnchorNode.setAttribute("href",     dataStr);
    downloadAnchorNode.setAttribute("download", "pixel_office_config.json");
    document.body.appendChild(downloadAnchorNode); // required for firefox
    downloadAnchorNode.click();
    downloadAnchorNode.remove();
}

async function importConfig(event: Event) {
            const input = event.target as HTMLInputElement;
            const file = input.files?.[0];
    if (!file) return;

    const reader = new FileReader();
    reader.onload = async function(e) {
        try {
            const config = JSON.parse((e.target as FileReader).result as string);
            if (config.pixel_office_config) {
                charConfig = JSON.parse(config.pixel_office_config);
            }
            if (config.pixel_office_collision) {
                collisionMap = JSON.parse(config.pixel_office_collision);
            }
            if (config.pixelOfficeRooms) {
                aiRooms = JSON.parse(config.pixelOfficeRooms);
            }
            if (config.pixel_ollama_api_url) {
                localStorage.setItem('pixel_ollama_api_url', config.pixel_ollama_api_url);
                const apiKeyInput = $('ollamaApiUrl');
                if (apiKeyInput) {
                    apiKeyInput.value = config.pixel_ollama_api_url;
                }
            }
            
            // Save to server
            await saveToServer();
            
            // Update UI
            renderCharacters();
            renderMinimapMarkers();
            renderGrid();
            renderRoomsList();
            
            alert('Configuration imported and saved to server.');
        } catch (error) {
            console.error('Error parsing JSON file', error);
            alert('Error importing configuration. Invalid file.');
        }
    };
    reader.readAsText(file);
    // Reset input so the same file can be selected again if needed
    input.value = '';
}

// ================= TRAYECTORIA Y CHARACTERS =================
function renderCharacters() {
    const list = $('characterList');
    list.innerHTML = '';

    charConfig.forEach(char => {
        const isSel = selectedCharId === char.id;
        // Calculate background (mismo q miniatura en index)
        const spriteStyle = `width: 32px; height: 64px; background-image: url('assets/characters/char_${char.id}.png'); background-position: 0px 0px; background-size: 224px 192px;`;

        const el = document.createElement('div');
        el.className = `flex flex-col gap-2 p-4 rounded-xl transition-all border-2 ${isSel ? 'bg-blue-900/60 border-blue-500 shadow-[0_0_15px_rgba(59,130,246,0.3)]' : 'bg-slate-800/80 border-slate-700 hover:bg-slate-700'}`;

        // Populate rooms for select
        let roomOptions = '<option value="">None</option>';
        aiRooms.forEach(r => {
            roomOptions += `<option value="${r.name}" ${char.room === r.name ? 'selected' : ''}>${r.name}</option>`;
        });

        let posText = char.x !== null ? `Coordinate: [${char.x}, ${char.y}]` : 'Random Position';
        
        el.innerHTML = `
            <div class="flex items-center gap-4">
                <div class="pixel-art border border-slate-900 rounded bg-slate-900 flex items-end justify-center pt-2 pb-1 shrink-0" style="width: 48px; height: 74px;">
                    <div style="${spriteStyle}"></div>
                </div>
                <div class="flex-1 min-w-0">
                    <label class="block text-xs text-slate-400 mb-1">Name</label>
                    <input type="text" value="${char.name}" data-act="charField" data-char-id="${char.id}" data-field="name" class="w-full bg-slate-900 border ${isSel ? 'border-blue-400' : 'border-slate-600'} rounded px-3 py-1.5 outline-none text-white text-sm focus:border-blue-400 transition-colors">
                    <div class="mt-1 text-[11px] ${char.x !== null ? 'text-green-400' : 'text-slate-400'} font-mono">${posText}</div>
                </div>
                <div class="flex flex-col items-center gap-2 shrink-0">
                     <div class="flex items-center gap-2" title="Show/Hide character">
                         <span class="text-[10px] text-slate-400 font-semibold uppercase">Visible</span>
                         <label class="relative inline-flex items-center cursor-pointer">
                             <input type="checkbox" class="sr-only peer" data-act="charField" data-char-id="${char.id}" data-field="visible" ${char.visible !== false ? 'checked' : ''}>
                             <div class="w-8 h-4 bg-slate-600 peer-focus:outline-none rounded-full peer peer-checked:after:translate-x-full peer-checked:after:border-white after:content-[''] after:absolute after:top-[2px] after:left-[2px] after:bg-white after:border-gray-300 after:border after:rounded-full after:h-3 after:w-3 after:transition-all peer-checked:bg-blue-500"></div>
                         </label>
                     </div>
                     <button data-act="selectCharForPlacement" data-char-id="${char.id}" class="${isSel ? 'bg-blue-600 text-white border border-blue-400 shadow-md' : 'bg-slate-700 text-slate-300 hover:bg-slate-600 border border-slate-600'} w-full text-xs font-bold py-1.5 px-3 rounded-lg transition-colors flex items-center justify-center gap-1">
                         📍 <span>${isSel ? 'Placing...' : 'Place'}</span>
                     </button>
                </div>
            </div>
            <div class="grid grid-cols-3 gap-2 mt-2">
                <div>
                    <label class="block text-[10px] text-slate-400 mb-1 uppercase">Role</label>
                    <input type="text" placeholder="E.g: Developer" value="${char.role || ''}" data-act="charField" data-char-id="${char.id}" data-field="role" class="w-full bg-slate-900 border border-slate-600 rounded px-2 py-1 outline-none text-white text-xs focus:border-blue-400 transition-colors">
                </div>
                <div>
                    <label class="block text-[10px] text-slate-400 mb-1 uppercase">Default Room</label>
                    <select data-act="charField" data-char-id="${char.id}" data-field="room" class="w-full bg-slate-900 border border-slate-600 rounded px-2 py-1 outline-none text-white text-xs focus:border-blue-400 transition-colors">
                        ${roomOptions}
                    </select>
                </div>
                <div>
                    <label class="block text-[10px] text-slate-400 mb-1 uppercase">Personality</label>
                    <select data-act="charField" data-char-id="${char.id}" data-field="personality" class="w-full bg-slate-900 border border-slate-600 rounded px-2 py-1 outline-none text-white text-xs focus:border-blue-400 transition-colors">
                        <option value="Worker" ${char.personality === 'Worker' ? 'selected' : ''}>Worker</option>
                        <option value="Restless" ${char.personality === 'Restless' ? 'selected' : ''}>Restless (Walks)</option>
                        <option value="Lazy" ${char.personality === 'Lazy' ? 'selected' : ''}>Lazy (Chatty)</option>
                    </select>
                </div>
            </div>
        `;
        list.appendChild(el);
    });
}

function updateCharItem(id: number, key: string, val: string | boolean | null) {
            (charConfig[id] as unknown as Record<string, unknown>)[key] = val;
    autoSave();
}

function updateCharName(id: number, val: string) {
    updateCharItem(id, 'name', val);
}

function selectCharForPlacement(id: number) {
    selectedCharId = id;
    $('mapInstruction').innerHTML = `Clickk on the map to place <span class="text-blue-400 font-bold">${charConfig[id].name}</span>`;
    renderCharacters();
    renderMinimapMarkers();
}

function handleMinimapClick(e: MouseEvent) {
    if (selectedCharId === null) return;
    const rect = $('minimapWrap').getBoundingClientRect();
    const clickX = e.clientX - rect.left;
    const clickY = e.clientY - rect.top;

    // map scaling
    const realX = clickX / MINIMAP_SCALE;
    const realY = clickY / MINIMAP_SCALE;
    const tX = Math.floor(realX / TILE_SIZE);
    const tY = Math.floor(realY / TILE_SIZE);

    if(tX >= 0 && tX < COLS && tY >= 0 && tY < ROWS) {
        charConfig[selectedCharId].x = tX;
        charConfig[selectedCharId].y = tY;
        autoSave();
        renderCharacters();
        renderMinimapMarkers();
        selectedCharId = null;
        $('mapInstruction').textContent = 'Select a character from the list to place them.';
        renderCharacters(); // quit highlights
    }
}

function renderMinimapMarkers() {
    const container = $('markersContainer');
    container.innerHTML = '';
    charConfig.forEach(char => {
        if(char.x !== null && char.y !== null) {
            const mk = document.createElement('div');
            const mx = (char.x * TILE_SIZE + TILE_SIZE/2) * MINIMAP_SCALE;
            const my = (char.y * TILE_SIZE + TILE_SIZE/2) * MINIMAP_SCALE;
            
            mk.className = `absolute w-5 h-5 -ml-2.5 -mt-5 pointer-events-auto cursor-pointer flex flex-col items-center justify-end z-10 ${selectedCharId === char.id ? 'animate-bounce' : ''}`;
            mk.style.left = mx + 'px';
            mk.style.top = my + 'px';
            
            mk.innerHTML = `
                 <div class="relative group" onclick="selectCharForPlacement(${char.id}); event.stopPropagation()">
                    <div class="w-5 h-5 bg-blue-500 rounded-full border-2 border-white shadow-md flex items-center justify-center text-[9px] font-bold text-white leading-none">
                        ${char.id + 1}
                    </div>
                    <div class="w-0.5 h-1.5 bg-blue-500 mx-auto"></div>
                    <div class="absolute bottom-full mb-1 left-1/2 -translate-x-1/2 whitespace-nowrap bg-black text-white text-[10px] px-1.5 py-0.5 rounded opacity-0 group-hover:opacity-100 pointer-events-none z-50">
                        ${char.name}
                    </div>
                </div>
            `;
            container.appendChild(mk);
        }
    });
}


// ================= EDITOR MAPS / SALAS IA =================
function setMapBrush(type: 'terrain' | 'room', value: number | null = null) {
    currentBrushType = type;
    
    // UI visual update
    document.querySelectorAll('.brush-btn').forEach(b => b.classList.remove('border-blue-400', 'bg-blue-900', 'shadow-[0_0_10px_rgba(59,130,246,0.5)]'));
    
    if (type === 'terrain') {
        currentTerrainValue = value;
        const b = $('brush-'+value);
        if(b) b.classList.add('border-blue-400', 'bg-blue-900', 'shadow-[0_0_10px_rgba(59,130,246,0.5)]');
        activeRoomId = null;
    } else if (type === 'room') {
        const b = $('brush-room');
        if(b) b.classList.add('border-blue-400', 'bg-blue-900', 'shadow-[0_0_10px_rgba(59,130,246,0.5)]');
        // Make sure a room is active if available
        if(!activeRoomId && aiRooms.length > 0) activeRoomId = aiRooms[0].id;
    }
    renderRoomsList();
}

function renderGrid() {
    const container = $('interactiveGrid');
    // Remove everything except background
    Array.from(container.children).forEach(c => {
        if(!c.classList.contains('grid-bg-img')) c.remove();
    });

    container.onmousedown = () => { isMouseDown = true; };
    window.onmouseup = () => { isMouseDown = false; autoSave(); };
    container.ondragstart = (e) => e.preventDefault();

    for(let y=0; y<ROWS; y++) {
        for(let x=0; x<COLS; x++) {
            const c = document.createElement('div');
            c.className = 'grid-cell cell-' + collisionMap[y][x];
            c.dataset.x = String(x); c.dataset.y = String(y);

            // Hover effects and paint
            c.onmouseenter = (e) => {
                $('coordTracker').textContent = `X: ${x}, Y: ${y}`;
                if(isMouseDown) paintCell(x,y, c);
            };
            c.onmousedown = (e) => {
                e.preventDefault();
                paintCell(x,y, c);
            };

            // Draw AI room colors ON TOP if it belongs to one
            const r = aiRooms.find(rm => rm.tiles.some(t => t.x===x && t.y===y));
            if(r) {
                // Blend color over terrain
                c.style.backgroundColor = hexToRgba(r.color, 0.4) ?? '';
                // outline
                c.style.border = `1px dashed ${r.color}`;
            }

            container.appendChild(c);
        }
    }
}

function paintCell(x: number, y: number, node: HTMLElement) {
    if (currentBrushType === 'terrain') {
        collisionMap[y][x] = currentTerrainValue as number;
        // Update class directly without redraw
        node.className = 'grid-cell cell-' + currentTerrainValue;
        // Keep room color if exists
        const r = aiRooms.find(rm => rm.tiles.some(t => t.x===x && t.y===y));
        if(r) {
            node.style.backgroundColor = hexToRgba(r.color, 0.4) ?? '';
            node.style.border = `1px dashed ${r.color}`;
        } else {
            node.style.backgroundColor = '';
            node.style.border = '';
        }

    } else if (currentBrushType === 'room') {
        if(!activeRoomId) return;
        const active = aiRooms.find(r => r.id === activeRoomId) as { id: number; color: string; tiles: { x: number; y: number }[] };
        
        let isMine = active.tiles.some(t => t.x===x && t.y===y);
        
        // Remove from other rooms first si hiciera falta
        aiRooms.forEach((room: { id: number; tiles: { x: number; y: number }[] }) => {
            if (room.id !== activeRoomId) {
                const oldLen = room.tiles.length;
                room.tiles = room.tiles.filter(t => !(t.x===x && t.y===y));
                if(oldLen !== room.tiles.length) {
                     const counterEl = $('roomCount_' + room.id);
                     if (counterEl) counterEl.textContent = 'Cells: ' + room.tiles.length;
                }
            }
        });

        if(!isMine) {
            active.tiles.push({x,y});
            node.style.backgroundColor = hexToRgba(active.color, 0.4) ?? '';
            node.style.border = `1px dashed ${active.color}`;
        } else {
            active.tiles = active.tiles.filter(t => !(t.x===x && t.y===y));
            node.style.backgroundColor = '';
            node.style.border = '';
        }
        
        // Update only counter for optimization
        const activeCounter = $('roomCount_' + activeRoomId);
        if (activeCounter) activeCounter.textContent = 'Cells: ' + active.tiles.length;
    }
}

function hexToRgba(hex: string, a = 1) {
    let result = /^#?([a-f\d]{2})([a-f\d]{2})([a-f\d]{2})$/i.exec(hex);
    return result ? `rgba(${parseInt(result[1], 16)}, ${parseInt(result[2], 16)}, ${parseInt(result[3], 16)}, ${a})` : null;
}


// ================= ROOMS (IA) =================
function addNewRoom() {
    const col = ROOM_COLORS[aiRooms.length % ROOM_COLORS.length];
    aiRooms.push({ id: Date.now(), name: 'Zone '+(aiRooms.length+1), color: col, tiles: [] });
    if(currentBrushType !== 'room') setMapBrush('room');
    activeRoomId = aiRooms[aiRooms.length-1].id;
    autoSave();
    renderRoomsList();
}

function updateRoom(id: number, val: string) {
    const r = aiRooms.find(x=>x.id===id);
    if(r) r.name = val;
    autoSave();
    
}

function removeRoom(id: number) {
    aiRooms = aiRooms.filter(x=>x.id!==id);
    if(activeRoomId === id) activeRoomId = null;
    autoSave();
    renderRoomsList();
    renderGrid();
    
}

function renderRoomsList() {
    const list = $('roomListDashboard');
    list.innerHTML = '';
    if(aiRooms.length===0) list.innerHTML = `<p class="text-xs text-slate-500 italic text-center mt-4">No mapped areas.</p>`;

    aiRooms.forEach(r => {
        const isSel = (activeRoomId === r.id && currentBrushType === 'room');
        const p = document.createElement('div');
        p.className = `flex flex-col gap-2 p-3 mb-2 rounded border transition-colors cursor-pointer ${isSel ? 'bg-slate-700 border-purple-400' : 'bg-slate-800 border-slate-600 hover:border-slate-400'}`;
        
        p.onclick = (e: MouseEvent) => {
            const tel = e.target as HTMLElement;
                if(tel.tagName!=='INPUT' && tel.tagName!=='BUTTON' && !tel.closest('button')) {
                setMapBrush('room');
                activeRoomId = r.id;
                renderRoomsList();
            }
        };

        p.innerHTML = `
            <div class="flex items-center gap-2">
                <div class="w-4 h-4 rounded shadow-inner shrink-0" style="background-color: ${r.color}"></div>
                <input type="text" value="${r.name}" data-act="updateRoom" data-room-id="${r.id}" class="flex-1 bg-slate-900 border ${isSel ? 'border-purple-400' : 'border-slate-700'} text-xs px-2 py-1 rounded text-white focus:outline-none">
                <button data-act="removeRoom" data-room-id="${r.id}" class="text-slate-500 hover:text-red-400 p-1 bg-slate-900 rounded border border-slate-700 shrink-0">
                    <svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><line x1="18" y1="6" x2="6" y2="18"></line><line x1="6" y1="6" x2="18" y2="18"></line></svg>
                </button>
            </div>
            <div class="text-[10px] text-slate-400 flex justify-between items-center px-1">
                <span id="roomCount_${r.id}">Cells: ${r.tiles.length}</span>
                ${isSel ? '<span class="text-purple-400 font-bold animate-pulse">● PAINTING</span>' : ''}
            </div>
        `;
        list.appendChild(p);
    });
}


// START
initApp();

// G36-C3 bridge: the dashboard markup and innerHTML templates still address
// handlers through inline onclick/onchange attributes, which are compiled in
// GLOBAL scope (classic-script semantics); module functions are module-scoped.
// C6c: the window bridge is gone. One delegated click+change pair resolves
// every interaction — static markup and rendered templates alike declare
// data-act (+ data-* args) and dispatch here; nothing touches globals.
type ActHandler = (el: HTMLInputElement | HTMLElement, ev: Event) => void;
const ACTS: Record<string, ActHandler> = {
    switchTab: (el) => switchTab((el as HTMLElement).dataset.tab!),
    setMapBrush: (el) =>
        setMapBrush(
            (el as HTMLElement).dataset.brushType as 'terrain' | 'room',
            (el as HTMLElement).dataset.brushValue != null
                ? Number((el as HTMLElement).dataset.brushValue)
                : null
        ),
    exportConfig: () => void exportConfig(),
    importBrowse: () => ($('importConfigInput') as HTMLInputElement).click(),
    importConfig: (_el, ev) => void importConfig(ev),
    saveAllAndGoToApp: () => void saveAllAndGoToApp(),
    logout: () => void logout(),
    plantIdea: () => void plantIdea(),
    refreshGraph: () => void loadGraph(true),
    connectNodes: () => void connectNodes(),
    refreshScene: () => void loadScene(true),
    saveStartup: () => void saveStartup(),
    addNewRoom: () => void addNewRoom(),
    saveApiKey: () => void saveApiKey(),
    applyEnvironmentSelection: () => void applyEnvironmentSelection(),
    minimap: (_el, ev) => handleMinimapClick(ev as MouseEvent),
    selectGraphNode: (el) => selectGraphNode((el as HTMLElement).dataset.id!),
    toggleBranch: (el, ev) => {
        ev.stopPropagation();
        toggleBranch((el as HTMLElement).dataset.id!);
    },
    selectCharForPlacement: (el) => selectCharForPlacement(Number((el as HTMLElement).dataset.charId)),
    charField: (_el, ev) => {
        const row = (ev.target as Element).closest('[data-char-id]') as HTMLElement | null;
        if (!row) return;
        const field = row.dataset.field!;
        const input = ev.target as HTMLInputElement;
        updateCharItem(Number(row.dataset.charId), field, field === 'visible' ? input.checked : input.value);
    },
    updateRoom: (el, ev) => updateRoom(Number((el as HTMLElement).dataset.roomId), (ev.target as HTMLInputElement).value),
    removeRoom: (el) => void removeRoom(Number((el as HTMLElement).dataset.roomId)),
};

function wireDashboardEvents() {
    document.addEventListener('click', (ev) => {
        const el = (ev.target as Element).closest('[data-act]') as HTMLElement | null;
        const h = el && ACTS[el.dataset.act!];
        if (h) h(el, ev);
    });
    document.addEventListener('change', (ev) => {
        const el = (ev.target as Element).closest('[data-act]') as HTMLElement | null;
        const h = el && ACTS[el.dataset.act!];
        if (h) h(el, ev);
    });
    const form = $('loginForm');
    if (form) form.addEventListener('submit', (ev) => { ev.preventDefault(); checkLogin(); });
}

// START
wireDashboardEvents();
initApp();

