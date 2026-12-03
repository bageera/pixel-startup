// G36-C4: classic-script globals from assets/*.js (loaded before the module):
// office-loop.js exposes window.PixelLoop; office-render.js window.OfficeRenderer.
declare const PixelLoop: any;
declare const OfficeRenderer: { start(opts: Record<string, unknown>): any };
// G36-C4: classic-scope implicit globals (bare writes land on window; reads match).
declare var ENV: any;
declare var ENV_ANCHORS: any;
declare var ENV_SCALE: any;
declare var __pixelFramePolicy: any;
declare var __roomsFromServer: any;
declare var __sceneOverlayComponents: any;
declare var __sceneOverlayEtag: any;
declare var environmentLabel: any;
declare var roomsInfo: any;
declare var simulationStarted: boolean;
declare var characters: any;
declare var webkitSpeechRecognition: any;


// G36-C4: the HUD ids are all present in the page markup. ponytail: `any` id cast —
// the HUD reaches canvas/input/div elements through one helper and per-element
// types are the C5 split's job; the port's behavior bar is identical call sites.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const $ = (id: string) => document.getElementById(id) as any;

// === i18n (EN/ES). Keys below; static markup uses data-i18n / data-i18n-ph / data-i18n-title.
const I18N = {
    en: {
        aiDirector: 'AI Director', log: 'Log', dashboard: 'Dashboard', email: 'Email', contacts: 'Contacts',
        time: 'Time:',
        briefing: 'Nocturnal Briefing',
        briefingLoading: 'Charon is preparing the briefing...',
        noBriefing: 'No briefing available.',
        briefingFailed: 'Failed to get briefing: ',
        ollamaNotConfigured: 'AI API (LiteLLM) not configured. Using basic mode...',
        ollamaConnError: 'Connection error with the AI API (LiteLLM). Check server availability.',
        sessionStarted: 'Session started. Ask window.characters to perform tasks.',
        systemGuide: 'System Guide',
        exampleCommand: 'Example: "Tell Charon to go to the Archives" or "Wardog, I want you to sit down and work"',
        inputPh: 'Type your command...',
        voiceTitle: 'Voice dictation',
        selectFilter: 'Select at least one filter',
        noEntries: 'No entries for this filter',
        loadingAccounts: 'Loading accounts...',
        syncStatus: 'Loading sync status...',
        contactPh: 'Search contacts by name, email, or org...',
        emailBack: '← Back',
        contactBack: '← Back to List',
        loading: 'Loading...',
        offline: 'offline',
        session: 'session', sessions: 'sessions',
        channels: 'channels',
        model: 'model', models: 'models',
        ownerLogin: 'Owner login',
        ownerLoginTitle: 'Owner login (AI Director + briefings)',
        ownerActive: 'Owner · session active',
        ownerActiveTitle: 'Owner session active — AI Director and briefings unlocked',
        panelDock: 'Dock / show panel',
        approveDispatch: 'Approve & dispatch',
        loginNeeded: 'Owner login required — use the 🔒 lock above.',
        officeStatus: 'office status', live: 'live', bindingVerified: 'runtime binding verified'
    },
    es: {
        aiDirector: 'Director IA', log: 'Registro', dashboard: 'Panel', email: 'Correo', contacts: 'Contactos',
        time: 'Tiempo:',
        briefing: 'Informe Nocturnal',
        briefingLoading: 'Charon está preparando el informe...',
        noBriefing: 'No hay informe disponible.',
        briefingFailed: 'Error al obtener el informe: ',
        ollamaNotConfigured: 'API de IA (LiteLLM) sin configurar. Modo básico...',
        ollamaConnError: 'Error de conexión con la API de IA (LiteLLM). Verifica la disponibilidad del servidor.',
        sessionStarted: 'Sesión iniciada. Pide a los personajes que realicen tareas.',
        systemGuide: 'Guía del sistema',
        exampleCommand: 'Ejemplo: «Dile a Charon que vaya a los Archivos» o «Wardog, siéntate a trabajar»',
        inputPh: 'Escribe tu comando...',
        voiceTitle: 'Dictado por voz',
        selectFilter: 'Selecciona al menos un filtro',
        noEntries: 'Sin entradas para este filtro',
        loadingAccounts: 'Cargando cuentas...',
        syncStatus: 'Cargando estado de sincronización...',
        contactPh: 'Busca contactos por nombre, email u organización...',
        emailBack: '← Volver',
        contactBack: '← Volver a la lista',
        loading: 'Cargando...',
        offline: 'sin conexión',
        session: 'sesión', sessions: 'sesiones',
        channels: 'canales',
        model: 'modelo', models: 'modelos',
        ownerLogin: 'Acceso propietario',
        ownerLoginTitle: 'Acceso de propietario (Director IA + informes)',
        ownerActive: 'Propietario · sesión activa',
        ownerActiveTitle: 'Sesión de propietario activa — Director IA e informes desbloqueados',
        panelDock: 'Anclar / mostrar panel',
        approveDispatch: 'Aprobar y enviar',
        loginNeeded: 'Se requiere acceso de propietario — usa el candado 🔒 arriba.',
        officeStatus: 'estado de la oficina', live: 'en vivo', bindingVerified: 'enlace de ejecución verificado'
    }
};
let LANG = localStorage.getItem('pixel_lang') ||
    (((navigator.language || 'en').toLowerCase().startsWith('es')) ? 'es' : 'en');

function t(key) {
    const d = I18N[LANG] || I18N.en;
    return (key in d) ? d[key] : (I18N.en[key] ?? key);
}

function applyI18n() {
    document.documentElement.lang = LANG;
    document.querySelectorAll<HTMLElement>('[data-i18n]').forEach(el => el.textContent = t(el.dataset.i18n));
    document.querySelectorAll<HTMLInputElement>('[data-i18n-ph]').forEach(el => el.placeholder = t(el.dataset.i18nPh));
    document.querySelectorAll<HTMLElement>('[data-i18n-title]').forEach(el => el.title = t(el.dataset.i18nTitle));
    const label = $('langLabel');
    if (label) label.textContent = LANG.toUpperCase();
    // Re-render JS-owned strings (presence chips) in the active language
    if (typeof pollRuntimePresence === 'function') pollRuntimePresence();
}

function setLang(lang: string) {
    LANG = lang;
    localStorage.setItem('pixel_lang', lang);
    applyI18n();
    renderOwnerAuth();
}

// G28: HUD collapse — hide all overlay chrome except the toggle itself.
function toggleHud() {
    const ui = $('ui');
    const hidden = ui.classList.toggle('hud-hidden');
    localStorage.setItem('pixel_hud_hidden', hidden ? '1' : '0');
}

// restore G28 HUD state at boot
if (localStorage.getItem('pixel_hud_hidden') === '1') {
    // G32 graceful degradation: resource-constrained devices drop animation/effects
const _nav = navigator as { hardwareConcurrency?: number; deviceMemory?: number };
if ((_nav.hardwareConcurrency && _nav.hardwareConcurrency <= 2) || (_nav.deviceMemory && _nav.deviceMemory <= 2))
  document.documentElement.classList.add('pixel-lite');
window.addEventListener('DOMContentLoaded', () => $('ui').classList.add('hud-hidden'));
}

// Panel dock — slide the control panel away; the tab-bar button re-pins to the
// right edge as a fixed handle. Preference survives reload.
function togglePanelDock() {
    const docked = document.body.classList.toggle('panel-docked');
    document.documentElement.style.overflowX = docked ? 'hidden' : '';
    localStorage.setItem('pixel_panel_docked', docked ? '1' : '0');
}

// Owner auth chip — state is SERVER truth (auth/check), never a client-side flag.
let OWNER_AUTHED = false;
function renderOwnerAuth() {
    const btn = $('ownerLoginBtn');
    if (!btn) return;
    // t() values are trusted constants (not user data) — static-safe innerHTML
    btn.innerHTML = OWNER_AUTHED ? '<span style="color:#4ade80;">🔓</span> ' + t('ownerActive')
                                 : '🔒 ' + t('ownerLogin');
    btn.title = OWNER_AUTHED ? t('ownerActiveTitle') : t('ownerLoginTitle');
}
async function refreshOwnerState() {
    try {
        let res = await fetch('/api/v1/auth/check', { credentials: 'same-origin' });
        if (res.status === 404) res = await fetch('/api/auth/check', { credentials: 'same-origin' });  // node-era parity fallback
        OWNER_AUTHED = res.ok;
    } catch (e) { OWNER_AUTHED = false; }
    renderOwnerAuth();
}
window.addEventListener('DOMContentLoaded', () => {
    if (localStorage.getItem('pixel_panel_docked') === '1') {
        document.body.classList.add('panel-docked');
        document.documentElement.style.overflowX = 'hidden';
    }
    refreshOwnerState();
});
        const canvas = $('gameCanvas');
// HiDPI render: the physical backing store doubles (fixed 2x regardless of
// devicePixelRatio — the owner asked for smooth sprites/backgrounds on every
// screen) while every draw keeps its logical 640x800 coordinates via
// ctx.scale, so sprites/backgrounds upscale with smoothing instead of blocky
// nearestPixels. office-render.js reads __pixelDpr to keep its env layer in
// logical units.
const PIXEL_DPR = 2;
canvas.width = Math.round(640 * PIXEL_DPR);
canvas.height = Math.round(800 * PIXEL_DPR);
canvas.style.width = '640px';
canvas.style.height = '800px';
const ctx = canvas.getContext('2d');
(window as unknown as Record<string, unknown>).ctx = ctx; // office-render.js draws name labels via the bare page-global ctx
(window as unknown as Record<string, unknown>).__pixelDpr = PIXEL_DPR;
// Smooth 2x: bilinear upscale on the DPR-scaled ctx, paired with the SVG
// unsharp filter on #gameCanvas (index.html) that restores edge definition —
// soft interiors, crisp outlines = the "hand drawn" look (nearest = blocky,
// bilinear alone = fuzzy).
ctx.imageSmoothingEnabled = true;
ctx.imageSmoothingQuality = 'high';
ctx.scale(PIXEL_DPR, PIXEL_DPR);

// Configuration
const TILE_SIZE = 32;
const SCALE = 2;        
// Placeholder colors (replace with real sprites)
const COLORS = {
    floor: '#d4c4b0',
    floorDark: '#c4b4a0',
    wall: '#8b7355',
    desk: '#8b4513',
    deskTop: '#deb887',
    chair: '#654321',
    computer: '#4a4a4a',
    plant: '#228b22',
    cabinet: '#a0522d',
    coffee: '#6f4e37',
    character: '#fdbcb4',
    characterShirt: '#4169e1',
    characterPants: '#2f4f4f'
};

// Character states
const ACTIONS = {
    IDLE: 'idle',
    WALKING: 'walking',
    WORKING: 'working',
    SITTING: 'sitting',
    DRINKING: 'drinking',
    READING: 'reading',
    PHONE: 'phone',
    OPENING_DOOR: 'opening_door'
};

const GRID_SIZE = 32;
const COLS = 20; // 640/32
const ROWS = 25; // 800/32
const MAX_IDLE_FRAMES = 60 * 5; // ~5 segundos a 60fps

// Collision matrix (0=Floor, 1=Wall/Furniture, 2=Door, 3=Chair)
let default_COLLISION_MAP = [[1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1],[1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1],[1,0,0,0,0,0,1,1,1,1,1,1,1,1,0,0,0,0,0,1],[1,0,0,0,0,0,1,1,0,0,0,0,0,1,0,0,0,0,0,1],[1,0,0,0,0,0,1,0,3,1,1,3,0,1,0,0,0,0,0,1],[1,0,0,0,0,0,1,0,3,1,1,3,0,1,0,0,0,0,0,1],[1,0,0,0,0,0,1,0,3,1,1,3,0,1,0,0,0,0,0,1],[1,0,0,0,0,0,1,0,0,0,0,0,0,1,0,0,0,0,0,1],[1,1,1,1,1,1,1,1,1,2,1,1,1,1,1,1,1,1,1,1],[1,1,1,1,1,1,1,1,1,2,1,1,1,1,1,1,1,1,1,1],[1,0,0,0,0,0,0,0,0,0,0,0,0,0,1,0,0,0,0,1],[1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,1],[1,0,1,1,1,1,1,1,1,1,1,0,0,0,3,1,1,3,0,1],[1,0,0,3,0,0,3,0,0,3,0,0,1,0,0,0,0,0,0,1],[1,0,0,0,0,0,0,0,0,0,0,0,1,0,3,1,1,3,0,1],[1,0,0,0,1,1,1,1,0,0,1,0,1,0,0,0,0,0,0,1],[1,0,0,3,0,0,3,0,0,3,0,0,1,0,1,0,0,0,0,1],[1,0,0,0,0,0,0,0,0,0,0,0,1,1,1,1,2,1,1,1],[1,1,1,1,1,1,1,1,1,1,0,0,1,1,1,1,2,1,1,1],[1,1,1,1,1,1,1,1,1,1,0,0,1,0,0,0,0,0,0,1],[1,0,0,0,0,0,0,0,0,0,0,0,1,0,0,0,0,0,0,1],[1,0,0,0,1,1,1,1,0,0,0,0,1,0,1,1,1,0,0,1],[1,0,0,0,0,0,0,0,0,0,0,0,1,0,0,3,0,0,0,1],[1,0,1,1,0,0,0,0,0,0,0,0,0,1,0,0,0,1,1,1],[1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1]];
let COLLISION_MAP = default_COLLISION_MAP;
try {
    const savedMap = localStorage.getItem('pixel_office_collision');
    if (savedMap) COLLISION_MAP = JSON.parse(savedMap);
} catch(e) {}

// Door states: { "x,y": true/false (true = abierta) }
let DOORS_OPEN: Record<string, boolean> = {};

// Pathfinder class (A*)
class Pathfinder {
    static findPath(startX: number, startY: number, endX: number, endY: number): { x: number; y: number }[] {
        if (endX < 0 || endX >= COLS || endY < 0 || endY >= ROWS) return [];
        if (COLLISION_MAP[endY][endX] === 1) return []; // Obstáculo
        
        const startNode = {x: startX, y: startY, g: 0, h: 0, f: 0, parent: null};
        const endNode = {x: endX, y: endY};
        
        const openList: any[] = [startNode];
        const closedList = new Set();
        
        while (openList.length > 0) {
            openList.sort((a, b) => a.f - b.f);
            const current = openList.shift();
            if (!current) continue;
            
            const pKey = `${current.x},${current.y}`;
            closedList.add(pKey);
            
            if (current.x === endNode.x && current.y === endNode.y) {
                let curr = current;
                const path: { x: number; y: number }[] = [];
                while (curr.parent) {
                    path.push({x: curr.x, y: curr.y});
                    curr = curr.parent;
                }
                return path.reverse();
            }
            
            const neighbors = [
                {x: 0, y: -1}, {x: 0, y: 1}, {x: -1, y: 0}, {x: 1, y: 0}
            ];
            
            for (let n of neighbors) {
                const nx = current.x + n.x;
                const ny = current.y + n.y;
                
                if (nx < 0 || nx >= COLS || ny < 0 || ny >= ROWS) continue;
                if (COLLISION_MAP[ny][nx] === 1) continue; 
                
                // No cruzar por encima de sillas, a menos que sea el destino exacto
                if (COLLISION_MAP[ny][nx] === 3 && (nx !== endNode.x || ny !== endNode.y)) continue;
                
                const nKey = `${nx},${ny}`;
                if (closedList.has(nKey)) continue;
                
                const cost = DOORS_OPEN[nKey] ? 1 : 10;
                const g = current.g + cost;
                const h = Math.abs(nx - endNode.x) + Math.abs(ny - endNode.y);
                const f = g + h;
                
                const existingNode = openList.find(node => node.x === nx && node.y === ny);
                if (existingNode && g > existingNode.g) continue;
                
                if (!existingNode) {
                    openList.push({x: nx, y: ny, g, h, f, parent: current});
                }
            }
        }
        return []; // Sin ruta
    }
}

// Sprite manager class (where you would load your real images)
class SpriteManager {
    imagesLoaded = false;
    sprites: Record<string, any> = {};
    constructor() {
        this.imagesLoaded = false;
        this.sprites = {};
        
        let loadCount = 0;
        const NUM_CHARS = 7;
        // chars only — the background is NOT counted: G22 applyEnvironment may
        // swap background.src (boot env != continental) while the 404 fallback
        // placeholder is still decoding, and that canceled load would strand
        // the count below totalImages forever -> imagesLoaded never true ->
        // permanently black canvas. The draw path guards bg.complete instead.
        const totalImages = NUM_CHARS;
        let triedFallbackBackground = false;

        const onLoad = () => {
            loadCount++;
            if (loadCount === totalImages) {
                this.imagesLoaded = true;
                console.log('All images loaded!');
            }
        };

        // Load user-provided office background, fallback to placeholder if missing
        this.sprites.background = new Image();
        this.sprites.background.crossOrigin = 'anonymous';
        this.sprites.background.onerror = () => {
            if (triedFallbackBackground) {
                console.error('Failed to load placeholder office background: assets/oficina-placeholder.png');
                return; // bg is not counted; the draw guard checks bg.complete
            }
            triedFallbackBackground = true;
            console.warn('assets/oficina.png not found. Using placeholder background instead.');
            this.sprites.background.src = 'assets/oficina-placeholder.png';
        };
        this.sprites.background.src = 'assets/oficina.png';

        // Load window.characters
        this.sprites.chars = [];
        for (let i = 0; i < NUM_CHARS; i++) {
            const img = new Image();
            img.crossOrigin = 'anonymous';
            img.src = `assets/characters/char_${i}.png`;
            img.onload = onLoad;
            img.onerror = () => {
                console.error(`Failed to load char_${i}.png`);
            };
            this.sprites.chars.push(img);
        }
    }

    drawCharacter(x, y, action, frame, facing = 'down', characterAttr = null) {
        if (!this.imagesLoaded) return;
        
        // === NUEVO SISTEMA ===
        // New character sheet dimensions: 112x96
        // Columns: 7 (112/16) -> Each frame is 16 wide
        // Rows: 3 (96/32) -> Each frame is 32 tall
        // Columns: [Idle] [Walk1] [Walk2] [Walk3] [Walk4] [Walk5] [Sitting]
        const sWidth = 16;
        const sHeight = 32;

        let rowY = 0;
        let flipX = false;

        // Configuration de direcciones según spritesheet char_0.png
        // Row 0: Front (Down)
        // Row 1: Back (Up)
        // Row 2: Profile (Right)
        if (facing === 'down') {
            rowY = 0;
        } else if (facing === 'up') {
            rowY = 1;
        } else if (facing === 'right') {
            rowY = 2;
        } else if (facing === 'left') {
            rowY = 2;
            flipX = true; // Horizontally flip the right profile
        }

        let colX = 1; // Default: static (idle - 2nd column position)
        let yOffset = 0;
        
        if (action === ACTIONS.SITTING) {
            // Las columnas 3, 4, 5, 6 son de estar sentados (ej. 3 es trabajando/leyendo)
            colX = 3; 
            // Lower the character a bit when sitting
            yOffset = 16; 
        } else if (action === ACTIONS.WALKING || action === ACTIONS.OPENING_DOOR) {
            // The walk cycle only uses columns 0, 1, and 2.
            // We do a "ping-pong" cycle: 0 (Stand) -> 1 (Step 1) -> 0 (Stand) -> 2 (Step 2)
            const walkFrame = Math.floor(frame / 6) % 4;
            if (walkFrame === 0) colX = 0;
            else if (walkFrame === 1) colX = 1;
            else if (walkFrame === 2) colX = 0;
            else if (walkFrame === 3) colX = 2;
        }

        const sx = colX * sWidth;
        const sy = rowY * sHeight;

        ctx.save();
        // Adjust to real size by applying scale
        // El sprite es de 16x32, con SCALE=2 se dibujará a 32x64 píxeles
        const renderScale = window.ENV_SCALE || SCALE;
        
        // Set origin at character feet (center of base)
        ctx.translate(x, y);

        // Shadow at feet
        ctx.fillStyle = 'rgba(0,0,0,0.2)';
        ctx.beginPath();
        ctx.ellipse(0, 0, 8 * renderScale, 3 * renderScale, 0, 0, Math.PI * 2);
        ctx.fill();

        if (flipX) {
            ctx.scale(-1, 1);
        }

        const charId = (characterAttr && (characterAttr as any).id !== undefined) ? (characterAttr as any).id : 0;
        const charIndex = charId % this.sprites.chars.length;
        const charImg = this.sprites.chars[charIndex];

        // Dibujar el nuevo sprite (centrado en X, hacia arriba en Y)
        ctx.drawImage(
            charImg, 
            sx, sy, sWidth, sHeight, 
            -(sWidth / 2) * renderScale, -sHeight * renderScale + yOffset, sWidth * renderScale, sHeight * renderScale
        );

        ctx.restore();
    }

    drawOfficeTile(x, y, type, target) {
        if (!this.imagesLoaded) return;

        const c = target || ctx;
        c.save();
        c.translate(x, y);

        // Only draw the full background
        if (type === 'background') {
            // complete-guard: mid-decode drawImage is a silent no-op (black
            // frame); the next frame draws once the sprite decodes
            if (this.sprites.background.complete) {
                c.drawImage(this.sprites.background, 0, 0);
            }
        }

        c.restore();
    }
}

// Character class
class Character {
    // G36-C4: classic-script dynamic fields (constructor + call sites assign freely);
    // concrete types land with the C5 per-view carve.
    [key: string]: any;
    constructor(x, y, id = 0) {
        this.id = id; this.name = "Character "+(id+1); // To give them different appearances
        this.x = x;
        this.y = y;
        this.targetX = x;
        this.targetY = y;
        this.path = []; // New property for the path
        this.action = ACTIONS.IDLE;
        this.facing = 'down';
        this.frame = 0;
        this.speed = 0.85; // pixel por frame - ligeramente más lento
        this.actionTimer = 0;
        this.nextActionTime = 200;
        this.sitting = false;
        this.isWaiting = false; // Flag for AI Director instructions
        this.targetTileX = null;
        this.targetTileY = null;
        this.lastX = x;
        this.lastY = y;
        this.stuckTimer = 0;
        
        // Random appearance based on ID
        this.outfitIndex = this.id % 6 + 1; // Outfit1 a Outfit6
        this.hairIndex = this.id % 8; // 0 a 7
    }

    update() {
        this.frame++;
        this.actionTimer++;

        if (!this.isWaiting) {
            const allowLongSit = (this.id === 1 && this.sitting);
            const staticAction = this.action !== ACTIONS.WALKING && (!this.sitting || !allowLongSit);
            if (staticAction && this.actionTimer > MAX_IDLE_FRAMES) {
                this.moveToRandomPosition();
                this.action = ACTIONS.WALKING;
                this.actionTimer = 0;
                this.nextActionTime = 100 + Math.random() * 200;
                this.sitting = false;
            }
        }

        if (this.action === ACTIONS.WALKING && this.path && this.path.length > 0) {
            const targetTile = this.path[0];
            // Center tile
            const targetPixelX = (targetTile.x * GRID_SIZE) + (GRID_SIZE / 2);
            const targetPixelY = (targetTile.y * GRID_SIZE) + (GRID_SIZE / 2);

            // OPEN DOOR IN ADVANCE:
            // If the tile we are going to (or the next) is a door, open it while walking towards it.
            let nextDoorTile: { x: number; y: number } | null = null;
            if (COLLISION_MAP[targetTile.y][targetTile.x] === 2) {
                nextDoorTile = targetTile;
            } else if (this.path.length > 1 && COLLISION_MAP[this.path[1].y][this.path[1].x] === 2) {
                nextDoorTile = this.path[1];
            }

            if (nextDoorTile) {
                const doorKey = `${nextDoorTile.x},${nextDoorTile.y}`;
                if (!DOORS_OPEN[doorKey]) {
                    const doorsToClose: string[] = [];
                    const dirs = [[0,0], [1,0], [-1,0], [0,1], [0,-1]];
                    for (let dir of dirs) {
                        const dxx = nextDoorTile.x + dir[0];
                        const dyy = nextDoorTile.y + dir[1];
                        if (dxx >= 0 && dxx < COLS && dyy >= 0 && dyy < ROWS && COLLISION_MAP[dyy][dxx] === 2) {
                            const dK = `${dxx},${dyy}`;
                            if (!DOORS_OPEN[dK]) {
                                DOORS_OPEN[dK] = true;
                                doorsToClose.push(dK);
                            }
                        }
                    }
                    if (doorsToClose.length > 0) {
                        setTimeout(() => {
                            for (let dK of doorsToClose) {
                                DOORS_OPEN[dK] = false;
                            }
                        }, 3000);
                    }
                }
            }
            
            const dx = targetPixelX - this.x;
            const dy = targetPixelY - this.y;
            const distance = Math.sqrt(dx * dx + dy * dy);

            if (distance < this.speed) {
                this.x = targetPixelX;
                this.y = targetPixelY;
                
                this.path.shift(); // Advance to next node
                
                if (this.path.length === 0) {
                    // Reached end of planned path
                    if (COLLISION_MAP[targetTile.y][targetTile.x] === 3) {
                        // Check if chair is already occupied by another character
                        const chairOccupied = window.characters.some(c => 
                            c !== this && 
                            c.action === ACTIONS.SITTING && 
                            Math.floor(c.x / GRID_SIZE) === targetTile.x && 
                            Math.floor(c.y / GRID_SIZE) === targetTile.y
                        );
                        
                        if (chairOccupied) {
                            // Chair is occupied, show message and find another
                            this.isTalking = true;
                            this.bubbleText = "Taken...";
                            this.bubbleTimer = 60;
                            
                            // Chair is occupied, find nearest free chair
                            const freeChair = this.findNearestFreeChair(targetTile.x, targetTile.y);
                            if (freeChair) {
                                this.moveTo(freeChair.x * GRID_SIZE + GRID_SIZE / 2, freeChair.y * GRID_SIZE + GRID_SIZE / 2);
                                return;
                            } else {
                                // No free chairs, stay standing
                                this.isTalking = true;
                                this.bubbleText = "No space";
                                this.bubbleTimer = 60;
                                this.action = ACTIONS.IDLE;
                                this.sitting = false;
                                this.actionTimer = 0;
                                this.nextActionTime = 100 + Math.random() * 200;
                                return;
                            }
                        }
                        
                        this.action = ACTIONS.SITTING;
                        this.sitting = true;
                        this.actionTimer = 0;
                        // Sitting for a while
                        this.nextActionTime = 500 + Math.random() * 500;
                        
                        // Face the desk depending on where we are:
                        // Scan a 2-tile radius to find the nearest obstacle (desk)
                        let deskDir: string | null = null;
                        let minDeskDist = Infinity;
                        for(let dy = -2; dy <= 2; dy++) {
                            for(let dx = -2; dx <= 2; dx++) {
                                if (dx===0 && dy===0) continue;
                                let checkY = targetTile.y + dy;
                                let checkX = targetTile.x + dx;
                                if(checkY >= 0 && checkY < ROWS && checkX >= 0 && checkX < COLS) {
                                    if (COLLISION_MAP[checkY][checkX] === 1) {
                                        let dist = Math.abs(dx) + Math.abs(dy);
                                        if (dist < minDeskDist || (dist === minDeskDist && dy > 0 && Math.abs(dy) > Math.abs(dx))) {
                                            minDeskDist = dist;
                                            if (Math.abs(dy) >= Math.abs(dx)) {
                                                deskDir = dy < 0 ? 'up' : 'down';
                                            } else {
                                                deskDir = dx < 0 ? 'left' : 'right';
                                            }
                                        }
                                    }
                                }
                            }
                        }
                        
                        if (deskDir) {
                            this.facing = deskDir;
                        } else {
                            this.facing = 'up'; // By default most chairs face up
                        }
                    } else {
                        this.action = ACTIONS.IDLE;
                        this.actionTimer = 0;
                        this.nextActionTime = 100 + Math.random() * 200;
                        this.sitting = false;
                    }
                }
            } else {
                // Advance
                this.x += (dx / distance) * this.speed;
                this.y += (dy / distance) * this.speed;
                
                // Determine direction based on dominant delta
                if (Math.abs(dx) > Math.abs(dy)) {
                    this.facing = dx > 0 ? 'right' : 'left';
                } else {
                    this.facing = dy > 0 ? 'down' : 'up';
                }
            }
        } else if (this.action === ACTIONS.WORKING || 
                   this.action === ACTIONS.READING ||
                   this.action === ACTIONS.DRINKING ||
                   this.action === ACTIONS.PHONE ||
                   this.action === ACTIONS.SITTING) {
            // Static actions
            if (this.actionTimer > this.nextActionTime + 150 && !this.isWaiting) {
                this.action = ACTIONS.IDLE;
                this.sitting = false;
                this.actionTimer = 0;
                this.nextActionTime = 100 + Math.random() * 200;
            }
        } else if (this.action === ACTIONS.IDLE && !this.sitting) {
            // Change action randomly
            if (this.actionTimer > this.nextActionTime && !this.isWaiting) {
                this.chooseRandomAction();
            }
        }

        // Random talk bubble logic
        if (this.bubbleTimer && this.bubbleTimer > 0) {
            this.bubbleTimer--;
            if (this.bubbleTimer <= 0) {
                this.isTalking = false;
                this.bubbleText = "";
            }
        } else if (Math.random() < 0.005 && !this.isTalking) {
            this.isTalking = true;
            this.bubbleTimer = 200 + Math.random() * 100;
            
            let texts = ["Hello?", "Done!", "...", "Checking", "OK", "How are you?", "Mmm", "Let's go!"];
            
            if (this.role) {
                texts.push(`I am ${this.role}`);
                texts.push(`Stuff about ${this.role}...`);
            }

            if (this.personality === 'Worker') {
                texts.push("Lots of work", "Focus...", "Productivity", "No breaks");
            } else if (this.personality === 'Restless') {
                texts.push("Can't stop", "Going for a walk", "Stretch legs", "Where to?");
            } else if (this.personality === 'Lazy') {
                texts.push("So sleepy", "Coffee please", "Is it Friday yet?", "Zzz...");
            }

            this.bubbleText = texts[Math.floor(Math.random() * texts.length)];
        }

        // Failsafe anti-bug: if it seems to walk but does not advance, force new path
        if (!this.isWaiting) {
            if (this.action === ACTIONS.WALKING) {
                const moved = Math.abs(this.x - this.lastX) + Math.abs(this.y - this.lastY);
                if (moved < 0.5) {
                    this.stuckTimer++;
                    if (this.stuckTimer > 150) {
                        this.moveToRandomPosition();
                        this.stuckTimer = 0;
                    }
                } else {
                    this.stuckTimer = 0;
                    this.lastX = this.x;
                    this.lastY = this.y;
                }
            } else {
                this.stuckTimer = 0;
                this.lastX = this.x;
                this.lastY = this.y;
            }
        }
    }

    chooseRandomAction() {
        const actions = [
            ACTIONS.WALKING,
            ACTIONS.WORKING,
            ACTIONS.DRINKING,
            ACTIONS.READING,
            ACTIONS.PHONE
        ];
        
        let weights = [0.4, 0.25, 0.1, 0.15, 0.1]; // Default (balanced)
        
        // Adjust weights based on personality
        if (this.personality === 'Worker') {
            weights = [0.2, 0.6, 0.05, 0.1, 0.05]; // Work a lot
        } else if (this.personality === 'Restless') {
            weights = [0.7, 0.1, 0.1, 0.05, 0.05]; // Mucho caminar
        } else if (this.personality === 'Lazy') {
            weights = [0.2, 0.1, 0.3, 0.2, 0.2]; // Mucho beber/leer/telefono
        }

        const random = Math.random();
        let sum = 0;
        let selectedAction = actions[0];

        for (let i = 0; i < actions.length; i++) {
            sum += weights[i];
            if (random < sum) {
                selectedAction = actions[i];
                break;
            }
        }

        this.action = selectedAction;
        this.actionTimer = 0;
        this.nextActionTime = 100 + Math.random() * 200;

        if (selectedAction === ACTIONS.WALKING) {
            this.moveToRandomPosition();
        }

        // Refresh UI
        const currentActionEl = $('currentAction');
        if (currentActionEl) {
            currentActionEl.textContent = this.getActionName(selectedAction);
        }
    }

    getActionName(action) {
        const names = {
            [ACTIONS.IDLE]: 'Descansando',
            [ACTIONS.WALKING]: 'Caminando',
            [ACTIONS.WORKING]: 'Trabajando',
            [ACTIONS.SITTING]: 'Sentado',
            [ACTIONS.DRINKING]: 'Tomando café',
            [ACTIONS.READING]: 'Leyendo',
            [ACTIONS.PHONE]: 'Al teléfono'
        };
        return names[action] || action;
    }

    
    getValidRandomTile(collideOthers = true) {
        let valid = false;
        let tx = 5, ty = 5;
        let attempts = 0;
        while(!valid && attempts < 2000) {
            tx = Math.floor(Math.random() * COLS);
            ty = Math.floor(Math.random() * ROWS);
            if (COLLISION_MAP[ty][tx] === 0 || COLLISION_MAP[ty][tx] === 3) {
               let occupied = false;
               if (collideOthers && typeof window.characters !== 'undefined') {
                   for (let c of window.characters) {
                       if (c !== this) {
                          let ctx = Math.floor(c.x / GRID_SIZE);
                          let cty = Math.floor(c.y / GRID_SIZE);
                          if (ctx === tx && cty === ty) occupied = true;
                          if (c.path && c.path.length > 0) {
                              let target = c.path[c.path.length - 1]; // their destination
                              if (target.x === tx && target.y === ty) occupied = true;
                          }
                       }
                   }
               }
               if (!occupied) valid = true;
            }
            attempts++;
        }
        return {x: tx, y: ty};
    }

    moveToRandomPosition() {
        if (this.defaultRoom && this.defaultRoom !== "" && this.defaultRoom !== "None") {
            if (Math.random() < 0.7 && roomsInfo) {
                const room = roomsInfo.find(r => r.name === this.defaultRoom);
                if (room && room.tiles && room.tiles.length > 0) {
                    const validTiles = room.tiles.filter(t => 
                        COLLISION_MAP[t.y]?.[t.x] === 0 || COLLISION_MAP[t.y]?.[t.x] === 3
                    );
                    if (validTiles.length > 0) {
                        const target = validTiles[Math.floor(Math.random() * validTiles.length)];
                        this.moveTo(target.x * GRID_SIZE + GRID_SIZE/2, target.y * GRID_SIZE + GRID_SIZE/2);
                        return;
                    }
                }
            }
        }
        const rt = this.getValidRandomTile(true);
        this.moveTo(rt.x * GRID_SIZE + GRID_SIZE/2, rt.y * GRID_SIZE + GRID_SIZE/2);
    }

    findNearestFreeChair(fromX, fromY) {
        // Buscar la silla libre más cercana
        let nearestChair: { x: number; y: number } | null = null;
        let minDistance = Infinity;
        
        for (let y = 0; y < ROWS; y++) {
            for (let x = 0; x < COLS; x++) {
                if (COLLISION_MAP[y] && COLLISION_MAP[y][x] === 3) {
                    // Verificar si está ocupada
                    const occupied = window.characters.some(c => 
                        c.action === ACTIONS.SITTING && 
                        Math.floor(c.x / GRID_SIZE) === x && 
                        Math.floor(c.y / GRID_SIZE) === y
                    );
                    
                    // Verificar si alguien ya va hacia esa silla
                    const reserved = window.characters.some(c => 
                        c !== this && 
                        c.path && c.path.length > 0 &&
                        c.path[c.path.length - 1].x === x &&
                        c.path[c.path.length - 1].y === y
                    );
                    
                    if (!occupied && !reserved) {
                        const dist = Math.abs(fromX - x) + Math.abs(fromY - y);
                        if (dist < minDistance) {
                            minDistance = dist;
                            nearestChair = {x, y};
                        }
                    }
                }
            }
        }
        
        return nearestChair;
    }


    moveTo(pixelX, pixelY) {
        const startTileX = Math.floor(this.x / GRID_SIZE);
        const startTileY = Math.floor(this.y / GRID_SIZE);
        let endTileX = Math.floor(pixelX / GRID_SIZE);
        let endTileY = Math.floor(pixelY / GRID_SIZE);

        // Evitar destino fuera del mapa o en pared
        if (endTileX < 0) endTileX = 0;
        if (endTileX >= COLS) endTileX = COLS - 1;
        if (endTileY < 0) endTileY = 0;
        if (endTileY >= ROWS) endTileY = ROWS - 1;

        if (COLLISION_MAP[endTileY][endTileX] === 1) {
            // Si el destino es pared, no ir
            this.action = ACTIONS.IDLE;
            return;
        }

        // Calcular ruta A*
        const newPath = Pathfinder.findPath(startTileX, startTileY, endTileX, endTileY);
        if (newPath && newPath.length > 0) {
            this.path = newPath;
            this.action = ACTIONS.WALKING;
            this.sitting = false;
            this.targetTileX = endTileX;
            this.targetTileY = endTileY;
        } else {
            this.action = ACTIONS.IDLE; // Destino inalcanzable
            this.targetTileX = null;
            this.targetTileY = null;
        }
    }

    draw(spriteManager) {
        spriteManager.drawCharacter(this.x, this.y, this.action, this.frame, this.facing, this);

        // Draw speech bubble if talking
        if (this.isTalking && this.bubbleText) {
            ctx.save();
            ctx.translate(this.x, this.y - 65);
            const padding = 4;
            ctx.font = "10px 'Courier New', Courier, monospace";
            const metrics = ctx.measureText(this.bubbleText);
            const width = metrics.width + padding * 2;
            const height = 14 + padding * 2;

            // Bubble background
            ctx.fillStyle = "white";
            ctx.beginPath();
            ctx.roundRect(-width/2, -height, width, height, 4);
            ctx.fill();
            ctx.strokeStyle = "rgba(0,0,0,0.2)";
            ctx.lineWidth = 1;
            ctx.stroke();

            // Bubble tail
            ctx.beginPath();
            ctx.moveTo(-4, 0);
            ctx.lineTo(4, 0);
            ctx.lineTo(0, 5);
            ctx.closePath();
            ctx.fill();

            // Bubble text
            ctx.fillStyle = "black";
            ctx.textAlign = "center";
            ctx.textBaseline = "middle";
            ctx.fillText(this.bubbleText, 0, -height/2 + 1);
            ctx.restore();
        }
    }
}

// Clase Oficina
class Office {
    [key: string]: any;
    constructor() {
        // Ya no necesitamos posiciones de muebles base porque vienen dibujados
        // en la imagen de fondo "Office Level 4.png". 
        // Mantenemos los arrays por si los queremos para colisiones en el futuro.
        this.desks = [];
        this.objects = [];
        this.chairs = [];
    }

    draw(spriteManager, target) {
        // Dibujar fondo completo (paredes, suelo y muebles)
        const c = target || ctx;
        spriteManager.drawOfficeTile(0, 0, 'background', c);

        // Parchear visualmente (abrir) las puertas si están abiertas
        c.save();
        for (let key in DOORS_OPEN) {
            if (DOORS_OPEN[key]) {
                const [tx, ty] = key.split(',').map(Number);
                // Calculamos si la casilla es par o impar para mantener el patrón cuadriculado
                const isEven = ((tx + ty) % 2) === 0;
                // Usamos tiles sin nada del suelo azul de la sala inferior (ej. X=4, Y=22 es par, X=5, Y=22 es impar)
                // Esto evita que entren recortes de muros u otros muebles en los bordes
                const srcX = isEven ? 4 : 5;
                const srcY = 22;

                c.drawImage(
                    spriteManager.sprites.background,
                    srcX * GRID_SIZE, srcY * GRID_SIZE, GRID_SIZE, GRID_SIZE,
                    tx * GRID_SIZE, ty * GRID_SIZE, GRID_SIZE, GRID_SIZE
                );
            }
        }
        c.restore();
    }
}

// Inicialización
const spriteManager = new SpriteManager();
        // office-render.js reads these identifiers bare (lexical at call time in the
        // classic page they lived in the shared script scope); mirror onto window.
        (window as unknown as Record<string, unknown>).spriteManager = spriteManager;
const office = new Office();
// office-render.js envLayer.blit calls office.draw(...) — without this mirror
// every env-layer rebuild throws ReferenceError (module scope ≠ page scope)
// and the canvas only ever shows the flat background fill (the "black office").
(window as unknown as Record<string, unknown>).office = office;
// office-render.js reads bare `canvas` (canvas.width/height in clear/fill + the
// drawImage path): without the mirror every frame throws
// "canvas is not defined" after the draw counter and nothing ever paints.
(window as unknown as Record<string, unknown>).canvas = canvas;

// Crear varios personajes (uno de cada tipo, del 0 al 5)


let startTime = Date.now();
            (window as unknown as Record<string, unknown>).startTime = startTime;
        (window as unknown as Record<string, unknown>).startTime = startTime;

// Click para mover manualmente al primer personaje




window.simulationStarted = true;
window.characters = [];

// === G22 environments: manifest-driven packs, loaded on demand ===
window.ENV = { id: 'continental', manifest: null };
window.ENV_SCALE = null;

async function fetchEnvironmentManifest(envId) {
    const res = await fetch('/assets/environments/' + encodeURIComponent(envId) + '.manifest.json');
    if (!res.ok) throw new Error('environment manifest unavailable: ' + envId);
    const manifest = await res.json();
    if (!manifest || !Array.isArray(manifest.collision)) {
        throw new Error('malformed environment manifest: ' + envId);
    }
    return manifest;
}

async function applyEnvironment(envId) {
    if (envId && envId === window.ENV.id) return; // no duplicate decode
    try {
        const manifest = await fetchEnvironmentManifest(envId);
        window.ENV = { id: manifest.id, manifest: manifest };
        if (manifest.id !== 'continental') {
            // Non-default packs own their topology; the dashboard-edited
            // continental collision layout keeps existing precedence.
            COLLISION_MAP = manifest.collision;
            localStorage.setItem('pixel_env_collision', JSON.stringify(manifest.collision));
        }
        if (typeof manifest.sprite_scale === 'number' && manifest.sprite_scale !== SCALE) {
            window.ENV_SCALE = manifest.sprite_scale;
        } else {
            window.ENV_SCALE = null;
        }
        if (manifest.anchors) window.ENV_ANCHORS = manifest.anchors;
        if (manifest.background) {
            const img = spriteManager.sprites.background;
            img.onerror = () => { console.warn('Environment background missing; legacy fallback'); };
            img.src = manifest.background; // decode happens once, on demand
        }
        // Room quick-nav points follow the environment anchors
        if (window.ENV_ANCHORS) {
            const anchors = window.ENV_ANCHORS;
            const byName = (name) => anchors[String(name).toLowerCase()];
            window.roomsInfo = (roomsInfo || []).map(r => {
                const a = byName(r.name);
                return a ? { ...r, x: a[0], y: a[1] } : r;
            });
            window.environmentLabel = (manifest.name || manifest.id);
        }
        console.log('Environment applied:', manifest.name || manifest.id);
    } catch (e) {
        // Graceful: keep the previous/legacy environment, never block the office
        console.warn('Environment switch failed, keeping current:', e.message);
    }
}
// === G22 end ===

// Load configuration from SERVER (not localStorage) - shared for all users
async function loadConfig() {
    window.characters = [];

    try {
        // Load collision map from server
        try {
            const collisionResponse = await fetch('/api/collision');
            const collisionData = await collisionResponse.json();
            if (collisionData && Array.isArray(collisionData)) {
                COLLISION_MAP = collisionData;
                console.log('Collision map loaded from server');
            }
        } catch(e) {
            console.log('Using default collision map');
        }

        // Load rooms from server (G33 authority: the materialized layout wins)
        try {
            const roomsResponse = await fetch('/api/rooms');
            const roomsData = await roomsResponse.json();
            if (roomsData && Array.isArray(roomsData) && roomsData.length > 0) {
                window.roomsInfo = roomsData.map(r => ({
                    id: r.id,
                    name: r.name,
                    x: r.tiles && r.tiles.length > 0 ? r.tiles[0].x : 0,
                    y: r.tiles && r.tiles.length > 0 ? r.tiles[0].y : 0,
                    tiles: r.tiles || []
                }));
                window.__roomsFromServer = true;
                console.log('Rooms loaded from server:', roomsInfo.length);
                if (typeof renderQuickRooms === 'function') renderQuickRooms();  // G33: follow the materialized layout
            }
        } catch(e) {
            console.log('Using default rooms');
        }

        const response = await fetch('/api/config');
        const config = await response.json();

        // G32-A feature flag: manifest-driven org components on the
        // office canvas (organizational decision in the startup config;
        // applied on the next boot, one fetch, no new loops).
        if ((config.startup || {}).scene_components === true) {
            try {
                const sres = await fetch('/api/v1/scene?scope=company', window.__sceneOverlayEtag ? { headers: { 'If-None-Match': window.__sceneOverlayEtag } } : {});
                if (sres.status === 200) {
                    const manifest = await sres.json();
                    window.__sceneOverlayEtag = sres.headers.get('ETag');
                    window.__sceneOverlayComponents = manifest.components || [];
                }
                // 304 → overlay stays as-is (no stale swap, no re-render loop)
            } catch (e) {
                console.log('scene overlay unavailable — office continues unflagged');
            }
        } else {
            window.__sceneOverlayComponents = null; // flag off = no chips
        }

        // G22: honor the persisted environment (default continental) before placing agents
        await applyEnvironment(
            (config && typeof config.environment === 'string' && config.environment) || 'continental');

        for (let i = 0; i < 6; i++) {
            let charConfig = config.agents.find(a => a.id === i);
            
            // Check if char is marked as inactive
            if (charConfig && charConfig.active === false) {
                continue;
            }

            let char = new Character(0, 0, i);
            
            if (charConfig) {
                char.name = charConfig.name || ("Character " + (i + 1));
                char.role = charConfig.role || "";
                char.defaultRoom = charConfig.room || "";
                char.personality = "Worker";
                // Use server position or random
                if (charConfig.x !== undefined && charConfig.y !== undefined) {
                    char.x = charConfig.x;
                    char.y = charConfig.y;
                } else {
                    let rt = char.getValidRandomTile(true);
                    char.x = rt.x * GRID_SIZE + GRID_SIZE/2;
                    char.y = rt.y * GRID_SIZE + GRID_SIZE/2;
                }
            } else {
                char.name = "Character " + (i + 1);
                let rt = char.getValidRandomTile(true);
                char.x = rt.x * GRID_SIZE + GRID_SIZE/2;
                char.y = rt.y * GRID_SIZE + GRID_SIZE/2;
            }
            char.targetX = char.x;
            char.targetY = char.y;
            window.characters.push(char);
        }
        
        // Update buttons after loading
        setTimeout(updateCharacterButtons, 100);
        
        // Initialize dynamic log system with loaded agents
        initLogSystem(config.agents);
        
    } catch(e) {
        console.error("Error loading config from server:", e);
        initDefault();
    }
    
    startTime = Date.now();
}

// AGENT_COLORS map — populated by initLogSystem from live /api/config
const AGENT_COLORS: Record<string, any> = {};

function initLogSystem(agents) {
    const colorMap = {
        0: { color: '#3b82f6', text: '#60a5fa' },   // blue
        2: { color: '#22c55e', text: '#4ade80' },   // green
        3: { color: '#818cf8', text: '#a5b4fc' },   // indigo
        4: { color: '#f97316', text: '#fb923c' },   // orange
        5: { color: '#ec4899', text: '#f9a8d4' },   // pink
        6: { color: '#ef4444', text: '#fca5a5' }    // red
    };

    const filterBar = $('logFilterBar');
    if (!filterBar) return;
    filterBar.innerHTML = '';

    // Clear and rebuild
    logFilters = {};
    for (const key in filterButtons) delete filterButtons[key];

    agents.forEach(agent => {
        const c = colorMap[agent.color] || { color: '#6b7280', text: '#9ca3af' };
        AGENT_COLORS[agent.id] = { name: agent.name, color: c.color, text: c.text };
        logFilters[agent.id] = true;

        const btn = document.createElement('button');
        btn.style.cssText = `display: flex; align-items: center; gap: 4px; background: ${c.color}1a; border: none; cursor: pointer; padding: 4px 8px; border-radius: 4px; transition: all 0.2s; opacity: 1;`;
        btn.innerHTML = `<span style="display: inline-block; width: 12px; height: 12px; background: ${c.color}; border-radius: 2px;"></span><span style="color: ${c.text};">${agent.name}</span>`;
        btn.onclick = () => toggleLogFilter(agent.id);
        filterBar.appendChild(btn);
        filterButtons[agent.id] = btn;
    });

    console.log('Log system initialized with', agents.length, 'agents');
}

function initDefault() {
    for (let i = 0; i < 6; i++) {
        let char = new Character(0, 0, i);
        let rt = char.getValidRandomTile(true);
        char.x = rt.x * GRID_SIZE + GRID_SIZE/2;
        char.y = rt.y * GRID_SIZE + GRID_SIZE/2;
        char.targetX = char.x;
        char.targetY = char.y;
        window.characters.push(char);
    }
}

canvas.addEventListener('click', (e) => {
    const rect = canvas.getBoundingClientRect();
    const x = (e.clientX - rect.left);
    const y = (e.clientY - rect.top);
    if (!window.simulationStarted) return;
    
    if (window.characters && window.characters.length > 0) {
        window.characters[0].moveTo(x, y);
        const act = $('currentAction');
        if(act) act.textContent = 'Movimiento manual';
    }
});

loadConfig();





// G32-A: the extracted renderer module owns the loop, the static
// environment layer and the flagged manifest-driven overlay. This file
// only describes the scene to it — repeated switches never re-loop.
const officeRenderer = OfficeRenderer.start({
canvas: canvas, // G36-C4: office-render falls back to the classic lexical `canvas`; modules don't share scope — pass it explicitly.
policy: PixelLoop.createFramePolicy({
        ambientMs: 100,
        activeMs: 33,
        animating: () => (window.characters || []).some(c => c.path && c.path.length > 0),
        lite: () => document.documentElement.classList.contains('pixel-lite')
            || (window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches)
    }),
});
if (window.__sceneOverlayComponents) officeRenderer.setOverlay(window.__sceneOverlayComponents);

// Hidden-tab discipline: on return, redraw once (rAF already suspends
// while hidden; large gaps are rejected by the stats ring).
document.addEventListener('visibilitychange', () => {
    const p = window.__pixelFramePolicy;
    if (p && !document.hidden) p.dirty = true;
});

// --- AI Chat Functions ---

// Read room mapping from dashboard if exists, otherwise use static defaults
// G33: the server's materialized layout (/api/rooms, procedural) wins;
// localStorage is only the offline/painted fallback.
window.roomsInfo = [];
try {
    const savedRooms = localStorage.getItem('pixelOfficeRooms');
    if (savedRooms && !window.__roomsFromServer) {
        const parsedRooms = JSON.parse(savedRooms);
        // Convert from painted format (array of tiles) to quick format (a central x,y point)
        window.roomsInfo = parsedRooms.map(r => {
            let centerX = 0, centerY = 0;
            if(r.tiles.length > 0) {
                // Pick a random tile from the room or use the first one
                const t = r.tiles[Math.floor(Math.random() * r.tiles.length)];
                centerX = t.x;
                centerY = t.y;
            }
            return { id: r.id, name: r.name, x: centerX, y: centerY, tiles: r.tiles };
        }).filter(r => r.tiles && r.tiles.length > 0);
    }
} catch(e) { }

if (roomsInfo.length === 0) {
    // G22: anchors default from the active environment manifest when present
    const envAnchors = (window.ENV && window.ENV.manifest && window.ENV.manifest.anchors) || null;
    const anchorAt = (key, fx, fy) => (envAnchors && envAnchors[key]) || [fx, fy];
    window.roomsInfo = [
        { id: 1, name: 'Reception', x: anchorAt('reception', 10, 7)[0],  y: anchorAt('reception', 10, 7)[1] },
        { id: 2, name: 'Workstations', x: anchorAt('workstations', 10, 14)[0], y: anchorAt('workstations', 10, 14)[1] },
        { id: 3, name: 'Archives', x: anchorAt('archives', 10, 21)[0], y: anchorAt('archives', 10, 21)[1] }
    ];
}

function renderQuickRooms() {
    const quicks = $('quickRooms');
    if(!quicks) return;
    quicks.innerHTML = '';
    
    roomsInfo.forEach(r => {
        const btn = document.createElement('button');
        btn.className = "px-2 py-1 bg-gray-700 hover:bg-blue-600 text-[10px] text-white rounded transition-colors border border-gray-600";
        btn.textContent = "Ir a " + r.name;
        btn.onclick = () => appendToPrompt(`ve a ${r.name}`);
        quicks.appendChild(btn);
    });
}

// G33: quick rooms follow the server-materialized layout; re-render
// when the async load replaces roomsInfo with the authoritative list.
renderQuickRooms();
const _origRebuild = () => setTimeout(renderQuickRooms, 0);
document.addEventListener('DOMContentLoaded', _origRebuild);
window.addEventListener('load', _origRebuild);

function appendToPrompt(text) {
    const input = $('aiPromptInput');
    if (input.value) {
        input.value += ' y ' + text;
    } else {
        input.value = text;
    }
    input.focus();
}

// Rich chat text: escape FIRST (LLM and user text are data, never markup),
// then light data-shaped formatting — "- " lines become a bulleted rail,
// "Label:" becomes a bold term, **bold** stands out, numbers get the accent.
function fmtLine(s) {
    return s
        .replace(/\*\*([^*]+)\*\*/g, '<strong class="text-white">$1</strong>')
        .replace(/(\d[\d.,]*%?)/g, '<span class="text-blue-300 font-medium">$1</span>');
}
function renderChatText(raw) {
    const lines = escapeHtml(raw || '').split('\n');
    const out: string[] = [];
    let list: string[] = [];
    const flush = () => {
        if (list.length) {
            out.push('<div class="border-l-2 border-purple-400/40 pl-2.5 my-1.5 space-y-1">' + list.join('') + '</div>');
            list = [];
        }
    };
    for (const line of lines) {
        const t = line.trim();
        if (!t) { flush(); continue; }
        if (t.startsWith('- ')) {
            const body = fmtLine(t.slice(2));
            const m = body.match(/^([^:<]{1,40}):\s*(.*)$/);
            list.push(m ? '<div><span class="text-gray-100 font-semibold">' + m[1] + '</span> ' + m[2] + '</div>'
                        : '<div>' + body + '</div>');
            continue;
        }
        flush();
        if (/:$/.test(t) && t.length < 60) {
            out.push('<div class="text-[10px] uppercase tracking-wider text-gray-400 mt-2 mb-1">' + t.replace(/:$/, '') + '</div>');
        } else {
            const body = fmtLine(t);
            const m = body.match(/^([^:<]{1,40}):\s+(.*)$/);   // "Bottom line:" / "Grabbing mail:" paragraph labels
            out.push(m ? '<div><span class="text-gray-100 font-semibold">' + m[1] + ':</span> ' + m[2] + '</div>'
                       : '<div>' + body + '</div>');
        }
    }
    flush();
    return out.join('');
}

function addChatMessage(sender, message, type = 'user') {
    const container = $('chatMessages');
    const history = $('chatHistory');

    const div = document.createElement('div');
    // Clases base
    div.className = 'flex flex-col p-3 rounded-lg border';

    // Estilos específicos según tipo
    if (type === 'user') {
        div.classList.add('bg-blue-900/40', 'border-blue-500/30', 'self-end', 'ml-8', 'w-4/5', 'items-end', 'ml-auto');
    } else {
        div.classList.add('bg-gray-700/50', 'border-gray-600/50', 'mr-8', 'w-4/5');
    }

    div.innerHTML = `
        <span class="text-[10px] uppercase font-bold mb-1 tracking-wider ${type === 'user' ? 'text-blue-300' : 'text-purple-400'}">${sender}</span>
        ${type === 'user'
            ? `<span class="text-xs text-gray-200 leading-snug text-right whitespace-pre-wrap">${escapeHtml(message)}</span>`
            : `<div class="text-xs text-gray-200 leading-snug space-y-1.5">${renderChatText(message)}</div>`}
    `;
    
    container.appendChild(div);
    // Hacer scroll abajo
    setTimeout(() => {
        history.scrollTop = history.scrollHeight;
    }, 10);
}

// Chief OFFER: dispatch <name> | <objective> → an approve-and-dispatch row.
// The click routes through the REAL executor (owner session == workload.owner);
// the task row is then on the board and every later chief answer can track it.
function addChiefOffer(target, objective) {
    const container = $('chatMessages');
    const history = $('chatHistory');
    const div = document.createElement('div');
    div.className = 'flex items-center justify-between gap-2 p-2.5 rounded-lg border border-purple-500/40 bg-purple-900/20 mr-8';
    div.innerHTML = `<div class="text-[11px] text-gray-300 leading-snug min-w-0">
        <div><span class="font-semibold text-gray-100">${escapeHtml(target)}</span></div>
        <div class="truncate" title="${escapeHtml(objective)}">${escapeHtml(objective)}</div>
    </div>`;
    const btn = document.createElement('button');
    btn.className = 'bg-blue-600 hover:bg-blue-500 text-white text-[11px] px-2.5 py-1.5 rounded transition-colors whitespace-nowrap';
    btn.textContent = t('approveDispatch');
    btn.onclick = () => chiefDispatch(target, objective, div, btn);
    div.appendChild(btn);
    container.appendChild(div);
    // G36-C4: classic bare `history` resolved to window.history (chat scroller out of
        // scope) - a silent no-op; kept verbatim, honestly typed.
        const hist = window.history as unknown as { scrollTop: number; scrollHeight: number };
        setTimeout(() => { hist.scrollTop = hist.scrollHeight; }, 10);
}

async function chiefDispatch(target: string, objective: string, offerDiv: HTMLElement, btn?: HTMLButtonElement) {
    if (btn) {
        btn.disabled = true;
        btn.textContent = '...';
    }
    try {
        const st = await fetch('/api/v1/office/state');
        if (!st.ok) throw new Error('office state HTTP ' + st.status);
        const state = await st.json();
        const emp = (state.employees || []).find(
            e => (e.display_name || '').toLowerCase() === target.toLowerCase()
        );
        if (!emp || !emp.binding_id) {
            throw new Error(target + " has no verified binding or dispatch grant");
        }
        const res = await fetch('/api/v1/capabilities/execute', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
                capability: 'delegate.' + emp.harness + '.task',
                scope: 'company',
                binding_id: emp.binding_id,
                request_key: 'chat-' + (window.crypto && crypto.randomUUID ? crypto.randomUUID() : String(Date.now()) + Math.random()),
                payload: { target_employee_id: emp.employee_id, objective: objective }
            })
        });
        const body = await res.json().catch(() => ({}));
        if (res.ok) {
            const r = body.result || body;
            offerDiv.remove();
            // G35-A R3: the board (office/state) exposes this row in
            // tasks.organizational — claim only what is projected.
            const stateWord = r.dispatched
                ? 'Dispatched'
                : (r.status === 'blocked'
                    ? 'Blocked'
                    : 'Not dispatched');
            const boardNote = r.task_id
                ? (r.dispatched
                    ? ' (running on the board)'
                    : ' (on the board under blocked — it will resume or be cancelled by you)')
                : '';
            addChatMessage('System',
                stateWord + ': ' + objective +
                (r.reason ? ' - ' + r.reason : '') +
                (r.blocker ? ' [' + r.blocker + ']' : '') + boardNote,
                'ai');
        } else {
            const err = (body.error || {}).message || body.detail || 'refused';
            addChatMessage('System', 'Dispatch refused (' + res.status + '): ' + err, 'ai');
            if (btn) {
                btn.disabled = false;
                btn.textContent = t('approveDispatch');
            }
        }
    } catch (e) {
        addChatMessage('System', 'Dispatch failed: ' + e.message, 'ai');
        if (btn) {
            btn.disabled = false;
            btn.textContent = t('approveDispatch');
        }
    }
}

// Nocturnal Briefing — Charon delivers AI-generated status report
async function getNocturnalBriefing() {
    const btn = $('briefingBtn');
    const originalHTML = btn.innerHTML;
    btn.disabled = true;
    btn.innerHTML = '<svg class="animate-spin w-4 h-4" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24"><circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle><path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z"></path></svg> ' + t('briefingLoading');
    
    try {
        const res = await fetch('/api/briefing/ai');
        if (res.status === 401) throw new Error(t('loginNeeded'));
        if (!res.ok) throw new Error('Briefing API error: ' + res.status);
        const data = await res.json();
        
        // Format the briefing text with line breaks for HTML
        const formatted = escapeHtml(data.briefing || t('noBriefing')).replace(/\n/g, '<br>');
        
        // Add as a special Charon briefing message
        const container = $('chatMessages');
        const history = $('chatHistory');
        const div = document.createElement('div');
        div.className = 'flex flex-col p-4 rounded-lg border bg-gradient-to-br from-purple-900/40 to-blue-900/30 border-purple-500/40 mr-8 w-full';
        div.innerHTML = `
            <div class="flex items-center gap-2 mb-2">
                <span class="text-[10px] uppercase font-bold tracking-wider text-purple-300">🕯️ Charon — Nocturnal Briefing</span>
                <span class="text-[10px] text-gray-500 ml-auto">${new Date(data.timestamp).toLocaleTimeString('en-US', {hour: 'numeric', minute: '2-digit'})}</span>
            </div>
            <div class="text-sm text-gray-200 leading-relaxed">${formatted}</div>
        `;
        container.appendChild(div);
        // G36-C4: classic bare `history` resolved to window.history (chat scroller out of
        // scope) - a silent no-op; kept verbatim, honestly typed.
        const hist = window.history as unknown as { scrollTop: number; scrollHeight: number };
        setTimeout(() => { hist.scrollTop = hist.scrollHeight; }, 10);
    } catch (err) {
        addChatMessage('System', t('briefingFailed') + err.message, 'ai');
    } finally {
        btn.disabled = false;
        btn.innerHTML = originalHTML;
    }
}

// Poblar botones de personajes
function updateCharacterButtons() {
    const container = $('quickChars');
    if (!container) return;
    
    container.innerHTML = '';
    window.characters.forEach(char => {
        const btn = document.createElement('button');
        btn.className = "px-2 py-0.5 bg-purple-900/50 hover:bg-purple-600 text-[10px] text-purple-200 rounded border border-purple-500/30 transition-colors";
        btn.textContent = char.name;
        btn.onclick = () => appendToPrompt(char.name + ', ');
        container.appendChild(btn);
    });
}

// Llamar inicial tras cargar personajes, y luego reintentar si no existían aún
setTimeout(updateCharacterButtons, 1000);

// Control por voz
const micBtn = $('micBtn');
const SpeechRecognition = (window as unknown as { SpeechRecognition?: unknown }).SpeechRecognition || window.webkitSpeechRecognition;
if (SpeechRecognition && micBtn) {
    const recognition = new SpeechRecognition();
    recognition.lang = 'es-ES';
    recognition.interimResults = false;
    let isRecording = false;

    micBtn.addEventListener('click', () => {
        if(isRecording) {
            recognition.stop();
            return;
        }
        recognition.start();
    });

    recognition.addEventListener('audiostart', () => {
        isRecording = true;
        micBtn.classList.remove('bg-gray-700', 'text-gray-300', 'hover:bg-gray-600');
        micBtn.classList.add('bg-red-600', 'text-white', 'hover:bg-red-500', 'animate-pulse');
    });

    recognition.addEventListener('audioend', () => {
        isRecording = false;
        micBtn.classList.add('bg-gray-700', 'text-gray-300', 'hover:bg-gray-600');
        micBtn.classList.remove('bg-red-600', 'text-white', 'hover:bg-red-500', 'animate-pulse');
    });

    recognition.addEventListener('result', (e) => {
        const transcript = e.results[0][0].transcript;
        const input = $('aiPromptInput');
        input.value = transcript;
        // Autoenviar comando una vez capturado
        $('aiPromptForm').dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }));
    });
    
    recognition.addEventListener('error', (e) => {
        console.error('Speech recognition error', e);
        isRecording = false;
        micBtn.classList.add('bg-gray-700', 'text-gray-300', 'hover:bg-gray-600');
        micBtn.classList.remove('bg-red-600', 'text-white', 'hover:bg-red-500', 'animate-pulse');
    });
} else if (micBtn) {
    micBtn.style.display = 'none';
}

$('aiPromptForm').addEventListener('submit', function(e) {
    e.preventDefault();
    const input = $('aiPromptInput');
    const command = input.value.trim();
    
    if (!command) return;
    
    addChatMessage('You', command, 'user');
    input.value = '';
    
    // Real Ollama API Integration
    // No client-side key needed - server proxies to Ollama
    
    if (false) { // Always use Ollama proxy now
        // Fallback Simulado Original
        addChatMessage('System', t('ollamaNotConfigured'), 'ai');
        setTimeout(() => {
            if (window.characters.length > 0) {
                // Check if "everyone" was mentioned
                const isAll = command.toLowerCase().includes('everyone');
                
                // Find the room
                let roomDest: any = null;
                for (let r of roomsInfo) {
                    if (command.toLowerCase().includes(r.name.toLowerCase())) {
                        roomDest = r;
                        break;
                    }
                }

                if (roomDest) {
                    const charsToMove: any[] = isAll ? characters : [characters.find((c: any) => command.toLowerCase().includes(c.name.toLowerCase())) || characters[Math.floor(Math.random() * characters.length)]];
                    
                    charsToMove.forEach(c => {
                        if (roomDest.tiles && roomDest.tiles.length > 0) {
                            const rt = roomDest.tiles[Math.floor(Math.random() * roomDest.tiles.length)];
                            c.moveTo(rt.x * GRID_SIZE + GRID_SIZE / 2, rt.y * GRID_SIZE + GRID_SIZE / 2);
                        } else {
                            c.moveTo(roomDest.x * GRID_SIZE + GRID_SIZE / 2, roomDest.y * GRID_SIZE + GRID_SIZE / 2);
                        }
                    });
                    addChatMessage('AI Director', 'Ok', 'ai');
                } else {
                    addChatMessage('AI Director', "I didn't understand... (Missing room)", 'ai');
                }
            }
        }, 1000);
        return;
    }

    // Calling Ollama API (server owns the nav JSON contract now)
    addChatMessage('AI Director', 'Thinking...', 'ai');

    const chiefMode = $('chiefHarness').value !== '';

    // Call Ollama API via server-side proxy
    fetch('/api/ai/chat', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(chiefMode ? { prompt: command, mode: 'chief' } : { prompt: command })
    })
    .then(res => {
        if (res.status === 401) throw t('loginNeeded');
        if(!res.ok) throw new Error('API Error');
        return res.json();
    })
    .then(data => {
        const responseText = data.response || '';
        if (typeof responseText !== 'string') throw new Error(t('ollamaConnError'));

        // Chief mode answers are prose (the chief evaluates/reports);
        // nav mode stays strict JSON actions.
        if (chiefMode && data.mode === 'chief') {
            const offerM = responseText.match(/OFFER: dispatch (.+) \| (.+)/);
            const runM = responseText.match(/RUN: ([^|\n]+) \| (.+)/);
            const prose = (offerM || runM)
                ? responseText.replace(offerM ? offerM[0] : runM![0], '').trim()
                : responseText;
            const msgs = $('chatMessages');
            if (msgs.lastChild && msgs.lastChild.textContent.includes('Thinking...')) {
                msgs.lastChild.remove();
            }
            addChatMessage('Chief (' + data.harness + ')', prose, 'ai');
            if (offerM) {
                addChiefOffer(offerM[1].trim(), offerM[2].replace(/^"|"$/g, '').trim());
            } else if (runM) {
                // Read-only task: the chat request IS the approval. Auto-dispatch.
                // ponytail: trusts the chief's read-only classification - if it
                // ever RUNs a side-effect, the audit trail (owner workload) shows it.
                const holder = document.createElement('div');
                msgs.appendChild(holder);
                chiefDispatch(runM[1].trim(), runM[2].replace(/^"|"$/g, '').trim(), holder);
                // G36-C4: classic bare `history` resolved to window.history (chat scroller out of
        // scope) - a silent no-op; kept verbatim, honestly typed.
        const hist = window.history as unknown as { scrollTop: number; scrollHeight: number };
        setTimeout(() => { hist.scrollTop = hist.scrollHeight; }, 10);
            }
            return;
        }

        let actions: any[] = [];
        try {
            actions = JSON.parse(responseText.trim());
        } catch(e) {
            throw new Error("Could not parse JSON");
        }

        if(!Array.isArray(actions) || actions.length === 0) {
             addChatMessage('AI Director', "I didn't understand where to send them.", 'ai');
             return;
        }

        const isChairFree = (x, y) => {
            return !window.characters.some(c => 
                (c.targetTileX === x && c.targetTileY === y) || 
                (c.action === ACTIONS.SITTING && Math.floor(c.x / GRID_SIZE) === x && Math.floor(c.y / GRID_SIZE) === y)
            );
        };

        actions.forEach(action => {
            const charObj = window.characters.find(c => c.name.toLowerCase() === action.character.toLowerCase());
            let roomObj: any = null;
            if(action.room) {
                roomObj = roomsInfo.find(r => r.name.toLowerCase() === action.room.toLowerCase());
            }
            
            if(charObj) {
                charObj.isWaiting = true; // If it receives an order from AI Director, it complies and waits (does not return to random idle)

                if (roomObj && roomObj.tiles && roomObj.tiles.length > 0) {
                    let possibleTiles = roomObj.tiles;
                    let userRequestedToSit = (action.sit || action.sit === "true");
                    
                    // Si pide sentarse, priorizamos las sillas (valor 3 en COLLISION_MAP)
                    if (userRequestedToSit) {
                        const chairTiles = roomObj.tiles.filter(t => COLLISION_MAP[t.y] && COLLISION_MAP[t.y][t.x] === 3 && isChairFree(t.x, t.y));
                        if (chairTiles.length > 0) {
                            possibleTiles = chairTiles;
                        } else {
                            // Buscar silla libre más cercana al centro de la sala por si la pintaron fuera de los tiles
                            let closestChair: { x: number; y: number } | null = null;
                            let minDistance = Infinity;
                            let rx = roomObj.x;
                            let ry = roomObj.y;
                            for (let y = 0; y < ROWS; y++) {
                                for (let x = 0; x < COLS; x++) {
                                    if (COLLISION_MAP[y] && COLLISION_MAP[y][x] === 3 && isChairFree(x, y)) {
                                        let dist = Math.abs(rx - x) + Math.abs(ry - y);
                                        if (dist < minDistance) {
                                            minDistance = dist;
                                            closestChair = {x, y};
                                        }
                                    }
                                }
                            }
                            if (closestChair) {
                                possibleTiles = [closestChair];
                            } else {
                                // Si no hay sillas libres, no se sienta. Buscamos de pie sacando las sillas.
                                const floorTiles = roomObj.tiles.filter(t => !COLLISION_MAP[t.y] || COLLISION_MAP[t.y][t.x] !== 3);
                                if (floorTiles.length > 0) possibleTiles = floorTiles;
                            }
                        }
                    }

                    const rt = possibleTiles[Math.floor(Math.random() * possibleTiles.length)];
                    if (userRequestedToSit && possibleTiles.length === 1 && possibleTiles[0].x !== undefined && COLLISION_MAP[possibleTiles[0].y] && COLLISION_MAP[possibleTiles[0].y][possibleTiles[0].x] === 3) {
                        charObj.moveTo(rt.x * GRID_SIZE + GRID_SIZE / 2, rt.y * GRID_SIZE + GRID_SIZE / 2);
                    } else {
                        charObj.moveTo(rt.x * GRID_SIZE + GRID_SIZE / 2, rt.y * GRID_SIZE + GRID_SIZE / 2);
                    }
                } else if (action.sit || action.sit === "true") {
                    // Buscar silla más cercana a la posición actual del personaje
                    let closestChair: { x: number; y: number } | null = null;
                    let minDistance = Infinity;
                    let cx = Math.floor(charObj.x / GRID_SIZE);
                    let cy = Math.floor(charObj.y / GRID_SIZE);
                    for (let y = 0; y < ROWS; y++) {
                        for (let x = 0; x < COLS; x++) {
                            if (COLLISION_MAP[y] && COLLISION_MAP[y][x] === 3 && isChairFree(x, y)) {
                                let dist = Math.abs(cx - x) + Math.abs(cy - y);
                                if (dist < minDistance) {
                                    minDistance = dist;
                                    closestChair = {x, y};
                                }
                            }
                        }
                    }
                    if (closestChair) {
                        charObj.moveTo(closestChair.x * GRID_SIZE + GRID_SIZE / 2, closestChair.y * GRID_SIZE + GRID_SIZE / 2);
                    } else {
                        // No hay silla y tampoco dio sala. Si ya está, se queje o ignore.
                    }
                }
            }
        });

        // Eliminar mensaje de "Thinking..." y poner el Ok
        const msgs = $('chatMessages');
        if(msgs.lastChild && msgs.lastChild.textContent.includes('Thinking...')) {
            msgs.lastChild.remove();
        }
        
        addChatMessage('AI Director', `Ok. Processed by Ollama for ${actions.length} actions.`, 'ai');
    })
    .catch(err => {
        console.error(err);
        if (typeof err === 'string') refreshOwnerState();  // authored 401 message → session state changed
        const msgs = $('chatMessages');
        if(msgs.lastChild && msgs.lastChild.textContent.includes('Thinking...')) msgs.lastChild.remove();
        addChatMessage('System', typeof err === 'string' ? err : t('ollamaConnError'), 'ai');
    });
});

// Save state to SERVER every 5 seconds (shared for all)
setInterval(async () => {
    if (typeof window.characters !== 'undefined' && window.characters.length > 0) {
        try {
            // Get current config from server
            const response = await fetch('/api/config');
            const config = await response.json();

            // G22 live reflection: the dashboard environment selector writes
            // config server-side; apply here (applyEnvironment no-ops on repeats)
            if (config.environment && config.environment !== window.ENV.id) {
                void applyEnvironment(config.environment);
            }

            // Update positions
            window.characters.forEach(char => {
                let agent = config.agents.find(a => a.id === char.id);
                if (agent) {
                    agent.x = char.x;
                    agent.y = char.y;
                }
            });
            
        // Save back to server
            await fetch('/api/config', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify(config)
            });
        } catch(e) {}
    }
}, 5000);

// Chief of Staff harness toggle: persist via the same owner config channel
(async () => {
const chiefSel = $('chiefHarness');
try {
    const cfg = await (await fetch('/api/config')).json();
    const saved = ((cfg.startup || {}).chief_harness) || '';
    if (['hermes', 'openclaw'].includes(saved)) chiefSel.value = saved;
} catch(e) {}
chiefSel.addEventListener('change', async () => {
    try {
        const config = await (await fetch('/api/config')).json();
        config.startup = Object.assign({}, config.startup, { chief_harness: chiefSel.value });
        await fetch('/api/config', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(config)
        });
        addChatMessage('System', chiefSel.value
            ? 'Chief of Staff is now ' + chiefSel.value + '. Chat messages will be evaluated and handled by it, or report on completed tasks.'
            : 'Chief of Staff cleared: Director handles movement commands only.', 'ai');
    } catch(e) {
        addChatMessage('System', 'Could not save the Chief of Staff selection (owner session required).', 'ai');
    }
});
})();

// NOTE: Removed position sync polling from server
// because it caused "teleporting" of window.characters between clients.
// Each client maintains its own local simulation.
// Positions are saved to server but not forced from it.

// Load agent messages from API (as temporary bubbles)
let lastAgentMessages = {};
async function loadAgentMessages() {
    try {
        const response = await fetch('/api/messages');
        const messages = await response.json();
        
        window.characters.forEach(char => {
            const newMsg = messages[char.id];
            // Only show if message changed and is not empty
            if (newMsg && newMsg.trim() !== '' && newMsg !== lastAgentMessages[char.id]) {
                lastAgentMessages[char.id] = newMsg;
                // Activar burbuja del juego (temporal, desaparece sola)
                char.isTalking = true;
                char.bubbleText = newMsg;
                char.bubbleTimer = 300; // ~5 segundos a 60fps
            }
        });
    } catch (e) {
        // Silence polling errors
    }
}

// Load commands from server to move agents
async function loadAgentCommands() {
    try {
        for (let char of window.characters) {
            const response = await fetch(`/api/agent/${char.id}/command`);
            const cmd = await response.json();
            
            if (cmd && cmd.action) {
                console.log(`[Command received] ${char.name}:`, cmd);
                
                if (cmd.action === 'move' && cmd.tileX !== undefined && cmd.tileY !== undefined) {
                    const pixelX = cmd.tileX * GRID_SIZE + GRID_SIZE / 2;
                    const pixelY = cmd.tileY * GRID_SIZE + GRID_SIZE / 2;
                    
                    // Check if already at destination
                    const currentTileX = Math.floor(char.x / GRID_SIZE);
                    const currentTileY = Math.floor(char.y / GRID_SIZE);
                    
                    if (currentTileX === cmd.tileX && currentTileY === cmd.tileY) {
                        // Arrived, confirm command
                        fetch(`/api/agent/${char.id}/command/ack`, { method: 'POST' });
                        
                        // If command includes sitting after moving
                        if (cmd.sitAfter) {
                            char.action = ACTIONS.SITTING;
                            char.sitting = true;
                            
                            // Notify backend of arrival and sitting
                            fetch(`/api/agent/${char.id}/arrived`, { 
                                method: 'POST',
                                headers: { 'Content-Type': 'application/json' },
                                body: JSON.stringify({ location: cmd.sitAfter ? 'office' : 'concierge' })
                            });
                        } else {
                            // Notify arrival without sitting
                            fetch(`/api/agent/${char.id}/arrived`, { 
                                method: 'POST',
                                headers: { 'Content-Type': 'application/json' },
                                body: JSON.stringify({ location: 'concierge' })
                            });
                        }
                    } else {
                        // Move to destination
                        char.moveTo(pixelX, pixelY);
                        char.isWaiting = true;
                    }
                    
                    // Mostrar burbuja
                    if (cmd.msg) {
                        char.isTalking = true;
                        char.bubbleText = cmd.msg;
                        char.bubbleTimer = 180;
                    }
                }
                else if (cmd.action === 'sit') {
                    char.isWaiting = true;
                    const tx = Math.floor(char.x / GRID_SIZE);
                    const ty = Math.floor(char.y / GRID_SIZE);
                    if (tx === cmd.tileX && ty === cmd.tileY) {
                        char.action = ACTIONS.SITTING;
                        char.sitting = true;
                        fetch(`/api/agent/${char.id}/command/ack`, { method: 'POST' });
                    }
                }
                else if (cmd.action === 'idle') {
                    char.isWaiting = false;
                    fetch(`/api/agent/${char.id}/command/ack`, { method: 'POST' });
                }
            }
        }
    } catch (e) {
        console.error('Error en loadAgentCommands:', e);
    }
}

// Poll every 1 second for faster response
setInterval(() => {
    loadAgentMessages();
    loadAgentCommands();
}, 1000);
loadAgentMessages();
loadAgentCommands();

// === SISTEMA DE LOG ===
const tabChat = $('tabChat');
const tabLog = $('tabLog');
const viewChat = $('viewChat');
const viewLog = $('viewLog');
const logEntries = $('logEntries');

// Log filters
let logFilters: Record<string, boolean> = {}; // Populated dynamically by initLogSystem()
let allLogs: any[] = []; // Cache de todos los logs

const filterButtons = {
    // Filter buttons populated dynamically by initLogSystem()
};

const filterStyles: Record<string, any> = {
    0: { active: 'rgba(59, 130, 246, 0.1)' },
    1: { active: 'rgba(249, 115, 22, 0.15)' },
    2: { active: 'rgba(34, 197, 94, 0.1)' }
};

function toggleLogFilter(agentId) {
    logFilters[agentId] = !logFilters[agentId];
    updateFilterButtons();
    // Re-render logs with applied filters
    renderLogs();
}

function updateFilterButtons() {
    Object.entries(filterButtons).forEach(([id, btn]: [string, any]) => {
        if (!btn) return;
        const active = logFilters[id];
        const style = filterStyles[id] || { active: 'rgba(107, 114, 128, 0.2)' };
        btn.style.opacity = active ? '1' : '0.4';
        btn.style.background = active ? style.active : 'transparent';
    });
}

function renderLogs() {
    logEntries.innerHTML = '';
    
    const filteredLogs = allLogs.filter(log => logFilters[log.agent] ?? false);
    
    if (filteredLogs.length === 0) {
        const activeFilters = Object.values(logFilters).some(Boolean);
        const noLogsMsg = (!activeFilters) 
            ? t('selectFilter')
            : t('noEntries');
        logEntries.innerHTML = `<div style="color: #6b7280; text-align: center; padding: 20px;">${noLogsMsg}</div>`;
        return;
    }
    
    filteredLogs.forEach(log => {
        if (!log.time || log.agent === undefined) return;
        
        const entry = document.createElement('div');
        entry.style.cssText = 'display: flex; align-items: flex-start; gap: 8px; padding: 8px; margin-bottom: 8px; background: rgba(31, 41, 55, 0.5); border-left: 2px solid; border-radius: 4px;';
        
        const agentMeta = {
            // AGENT_COLORS populated dynamically by initLogSystem()
        }[log.agent] || { name: `Agent ${log.agent}`, color: '#6b7280', text: '#9ca3af' };
        
        entry.style.borderLeftColor = agentMeta.color;
        
        const msg = log.msg || log.action || 'No message';
        
        entry.innerHTML = `
            <span style="color: #6b7280; font-size: 10px; white-space: nowrap;">${log.time}</span>
            <span style="color: ${agentMeta.text}; font-weight: bold;">[${agentMeta.name}]</span>
            <span style="color: #d1d5db;">${msg}</span>
        `;
        
        logEntries.appendChild(entry);
    });
    
    // Scroll to bottom
    const container = $('logContainer');
    if (container) container.scrollTop = container.scrollHeight;
}

const tabEmail = $('tabEmail');
const viewEmail = $('viewEmail');
const tabContacts = $('tabContacts');
const viewContacts = $('viewContacts');

function setActiveTab(active) {
    // Reset all tabs
    [tabChat, tabLog, tabEmail, tabContacts].forEach(t => {
        t.classList.remove('text-blue-400', 'border-b-2', 'border-blue-400');
        t.classList.add('text-gray-400');
    });
    // Hide all views
    viewChat.classList.add('hidden');
    viewLog.classList.add('hidden');
    viewEmail.classList.add('hidden');
    viewContacts.classList.add('hidden');
    // Activate selected
    active.classList.add('text-blue-400', 'border-b-2', 'border-blue-400');
    active.classList.remove('text-gray-400');
}

// Switch between tabs
tabChat.addEventListener('click', () => {
    setActiveTab(tabChat);
    viewChat.classList.remove('hidden');
});

tabLog.addEventListener('click', () => {
    setActiveTab(tabLog);
    viewLog.classList.remove('hidden');
    refreshLog();
});

tabEmail.addEventListener('click', () => {
    setActiveTab(tabEmail);
    viewEmail.classList.remove('hidden');
    refreshEmail();
});

tabContacts.addEventListener('click', () => {
    setActiveTab(tabContacts);
    viewContacts.classList.remove('hidden');
    loadSyncStatus();
    $('contactSearch').focus();
});

// Load log from API (consistent format)
async function refreshLog() {
    try {
        const response = await fetch('/api/log');
        const logs = await response.json();
        
        // Save to cache
        allLogs = logs;
        
        if (!Object.values(logFilters).some(Boolean)) {
            logFilters = { 0: true, 1: true, 2: true };
            updateFilterButtons();
        }
        
        // Render with applied filters
        renderLogs();
        
    } catch (e) {
        console.error('Error loading log:', e);
        const errMsg = (e && e.message) ? e.message : 'Desconocido';
        logEntries.innerHTML = `<div style="color: #ef4444; text-align: center; padding: 20px;">Error loading log<br><span style='font-size:11px;color:#9ca3af;'>${errMsg}</span></div>`;
        setTimeout(() => {
            if (!viewLog.classList.contains('hidden')) {
                refreshLog();
            }
        }, 3000);
    }
}

function clearLog() {
    logEntries.innerHTML = '<div class="text-gray-500 text-center py-4">Log cleared</div>';
}

// Refresh log every 2 seconds if visible
setInterval(() => {
    if (!viewLog.classList.contains('hidden')) {
        refreshLog();
    }
}, 2000);

updateFilterButtons();

// === Email Panel Logic ===
let emailCache = [];
let emailRefreshTimer = null;
let emailAccounts: any[] = [];
let emailCategories = [];
let selectedAccountId = null;
let selectedCategory = 'all';

async function loadEmailAccounts() {
    try {
        const res = await fetch('/api/email/accounts');
        const data = await res.json();
        emailAccounts = data.accounts || [];
        emailCategories = data.categories || [];
        renderAccountChips();
    } catch (e) {
        console.error('Failed to load email accounts:', e);
    }
}

function renderAccountChips() {
    const chipsEl = $('emailAccountChips');
    if (!chipsEl) return;
    const filtered = selectedCategory === 'all'
        ? emailAccounts
        : emailAccounts.filter(a => a.category === selectedCategory);
    if (!filtered.length) {
        chipsEl.innerHTML = '<span style="color: #6b7280; font-size: 11px; padding: 4px 8px;">No accounts in this category</span>';
        return;
    }
    chipsEl.innerHTML = filtered.map(a => {
        const isSelected = a.id === selectedAccountId;
        const bg = isSelected ? (a.color || '#2563eb') : '#374151';
        const opacity = a.configured ? '1' : '0.4';
        return `<button class="email-account-chip" data-id="${a.id}" style="white-space: nowrap; font-size: 11px; padding: 5px 10px; border-radius: 4px; border: none; cursor: pointer; background: ${bg}; color: white; opacity: ${opacity}; display: flex; align-items: center; gap: 4px;">
            <span>${a.icon || '📧'}</span>
            <span>${escapeHtml(a.name)}</span>
            <span id="chip-unread-${a.id}" style="font-size: 9px; background: rgba(0,0,0,0.3); border-radius: 8px; padding: 1px 5px; display: none;"></span>
        </button>`;
    }).join('');
    chipsEl.querySelectorAll('.email-account-chip').forEach(el => {
        el.addEventListener('click', () => {
            const id = el.dataset.id;
            const acct = emailAccounts.find(a => a.id === id);
            if (acct && !acct.configured) return;
            selectedAccountId = id;
            renderAccountChips();
            refreshEmail();
        });
    });
}

// Category tab handlers
document.querySelectorAll<HTMLElement>('.email-cat-btn').forEach(btn => {
    btn.addEventListener('click', () => {
        document.querySelectorAll<HTMLElement>('.email-cat-btn').forEach(b => {
            b.style.background = '#374151';
            b.style.color = '#d1d5db';
        });
        btn.style.background = '#2563eb';
        btn.style.color = 'white';
        selectedCategory = btn.dataset.cat as string;
        selectedAccountId = null;
        renderAccountChips();
        // Auto-select first account in category
        const filtered = selectedCategory === 'all'
            ? emailAccounts.filter(a => a.configured)
            : emailAccounts.filter(a => a.category === selectedCategory && a.configured);
        if (filtered.length) {
            selectedAccountId = filtered[0].id;
            renderAccountChips();
            refreshEmail();
        } else {
            const listEl = $('emailList');
            if (listEl) listEl.innerHTML = '<div style="padding: 16px; font-size: 12px; color: #6b7280; text-align: center;">No configured accounts in this category</div>';
        }
    });
});

async function refreshEmail() {
    const listEl = $('emailList');
    if (!listEl) return;
    if (!selectedAccountId) {
        listEl.innerHTML = '<div style="padding: 16px; font-size: 12px; color: #6b7280; text-align: center;">Select an account to view inbox</div>';
        return;
    }
    const acct = emailAccounts.find(a => a.id === selectedAccountId);
    listEl.innerHTML = `<div style="padding: 12px; font-size: 12px; color: #6b7280; text-align: center; border-bottom: 1px solid #374151;">${acct ? acct.icon + ' ' + escapeHtml(acct.name) : ''} — ${t('loading')}</div>`;
    try {
        const res = await fetch(`/api/email/inbox?limit=20&account=${selectedAccountId}`);
        const data = await res.json();
        if (data.error) {
            listEl.innerHTML = `<div class="text-red-400 text-center py-4 text-xs">Error: ${data.error}</div>`;
            return;
        }
        emailCache = data.emails || [];
        renderEmailList(emailCache);
    } catch (e) {
        listEl.innerHTML = `<div class="text-red-400 text-center py-4 text-xs">Connection error: ${e.message}</div>`;
    }
}

function renderEmailList(emails) {
    const listEl = $('emailList');
    if (!emails.length) {
        listEl.innerHTML = '<div class="text-gray-500 text-center py-4 text-xs">No emails found</div>';
        return;
    }
    listEl.innerHTML = emails.map(e => {
        const dateStr = e.date ? new Date(e.date).toLocaleString('en-US', {month:'short',day:'numeric',hour:'2-digit',minute:'2-digit'}) : '';
        const unreadClass = e.seen ? 'opacity-60' : 'border-l-2 border-blue-400';
        return `<div class="email-item p-2.5 border-b border-gray-700 cursor-pointer hover:bg-gray-700/50 transition-colors ${unreadClass}" data-id="${e.id}">
            <div class="flex items-center justify-between mb-1">
                <span class="text-xs font-bold text-gray-200 truncate flex-1">${escapeHtml(e.from || '?')}</span>
                <span class="text-[10px] text-gray-500 ml-2 flex-shrink-0">${dateStr}</span>
            </div>
            <div class="text-xs text-gray-400 truncate">${escapeHtml(e.subject || '(no subject)')}</div>
        </div>`;
    }).join('');

    // Attach click handlers
    listEl.querySelectorAll('.email-item').forEach(el => {
        el.addEventListener('click', () => openEmail(el.dataset.id));
    });
}

async function openEmail(id) {
    const detailEl = $('emailDetail');
    const listEl = $('emailList');
    if (!detailEl) return;
    detailEl.innerHTML = '<div class="text-gray-500 text-center py-4 text-xs">' + t('loading') + '</div>';
    listEl.classList.add('hidden');
    detailEl.classList.remove('hidden');
    $('emailBackBtn').classList.remove('hidden');

    try {
        const acctParam = selectedAccountId ? `?account=${selectedAccountId}` : '';
        const res = await fetch(`/api/email/${id}${acctParam}`);
        const data = await res.json();
        if (data.error) {
            detailEl.innerHTML = `<div class="text-red-400 text-center py-4 text-xs">Error: ${data.error}</div>`;
            return;
        }
        const dateStr = data.date ? new Date(data.date).toLocaleString() : '';
        detailEl.innerHTML = `
            <div class="p-3 border-b border-gray-700">
                <div class="text-sm font-bold text-gray-100 mb-1">${escapeHtml(data.subject || '(no subject)')}</div>
                <div class="text-xs text-gray-400 mb-1">From: ${escapeHtml(data.from || '?')}</div>
                <div class="text-xs text-gray-400 mb-1">To: ${escapeHtml(data.to || '?')}</div>
                <div class="text-[10px] text-gray-500">${dateStr}</div>
            </div>
            <div class="p-3 text-xs text-gray-300 whitespace-pre-wrap overflow-y-auto" style="max-height: 400px;">${escapeHtml(data.body || '(empty)')}</div>
        `;
    } catch (e) {
        detailEl.innerHTML = `<div class="text-red-400 text-center py-4 text-xs">Error: ${e.message}</div>`;
    }
}

function closeEmail() {
    $('emailList').classList.remove('hidden');
    $('emailDetail').classList.add('hidden');
    $('emailBackBtn').classList.add('hidden');
}

async function pollUnread() {
    try {
        const res = await fetch('/api/email/unread/all');
        const data = await res.json();
        let totalUnread = 0;
        Object.entries(data as Record<string, { unread?: number }>).forEach(([id, info]) => {
            const count = info.unread || 0;
            totalUnread += count;
            const chipBadge = $(`chip-unread-${id}`);
            if (chipBadge) {
                if (count > 0) {
                    chipBadge.textContent = count > 99 ? '99+' : count;
                    chipBadge.style.display = 'inline';
                } else {
                    chipBadge.style.display = 'none';
                }
            }
        });
        const badge = $('emailBadge');
        if (totalUnread > 0) {
            badge.textContent = totalUnread > 99 ? '99+' : totalUnread;
            badge.classList.remove('hidden');
        } else {
            badge.classList.add('hidden');
        }
    } catch (e) {
        // silently fail
    }
}

function escapeHtml(s) {
    const div = document.createElement('div');
    div.textContent = s || '';
    return div.innerHTML;
}

// Load accounts on startup, then poll unread counts
loadEmailAccounts();
pollUnread();
setInterval(pollUnread, 60000);

// Owner login for authed AI features (G2): POST /api/auth/login sets an HttpOnly
// session cookie; AI Director chat + briefings then work in this kiosk view.
async function ownerLogin() {
    const pw = (typeof prompt === 'function') ? prompt('Owner password:') : null;
    if (!pw) return;
    try {
        const res = await fetch('/api/auth/login', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ password: pw })
        });
        if (res.ok) { OWNER_AUTHED = true; renderOwnerAuth(); addChatMessage('System', 'Owner session established. AI Director unlocked.', 'ai'); }
        else { OWNER_AUTHED = false; renderOwnerAuth(); addChatMessage('System', 'Login failed (' + res.status + ').', 'ai'); }
    } catch (e) { addChatMessage('System', 'Login error: ' + e.message, 'ai'); }
}

// === Agent runtime presence chips (Hermes + OpenClaw) ===
async function pollRuntimePresence() {
    try {
        const res = await fetch('/api/presence');
        const p = await res.json();
        const box = $('runtimeChips');
        if (!box || !p) return;
        // Collapsed HUD: icon strip — status dots only, detail stays in the tooltip.
        const compact = $('ui').classList.contains('hud-hidden');
        const detail = (runtime) => (p.agents || [])
            .filter(a => a.runtime === runtime)
            .map(a => `${a.name}: ${a.detail}`).join('\n') || 'offline';
        const chip = (label, short, online, tip) => {
            const dot = online ? '#4ade80' : '#6b7280';
            // Collapsed: dot + short tag (state color + tooltip carry the rest)
            return `<span style="color:#9ca3af;${compact ? 'font-size:10px;' : ''}" title="${detail(tip).replace(/"/g, '&quot;')}"><span style="color:${dot};">●</span> ${compact ? short : label}</span>`;
        };
        const h = p.hermes || {};
        const oc = p.openclaw || {};
        const gwRunning = h.gateway && h.gateway.state === 'running';
        const hLabel = gwRunning
            ? `Hermes · ${h.sessions.length} ${t(h.sessions.length === 1 ? 'session' : 'sessions')}${(h.platforms || []).length ? ' · ' + t('channels') + ': ' + h.platforms.join(',') : ''}`
            : 'Hermes · ' + t('offline');
        const hShort = gwRunning ? `Hermes·${h.sessions.length}` : 'Hermes·off';
        const ocShort = oc.online ? (oc.models ? `OpenClaw·${oc.models.length}` : 'OpenClaw') : 'OpenClaw·off';
        box.innerHTML =
            chip(hLabel, hShort, !!h.online, 'hermes') +
            chip(oc.online
                ? (oc.models ? `OpenClaw · ${oc.models.length} ${t(oc.models.length === 1 ? 'model' : 'models')}` : 'OpenClaw')
                : 'OpenClaw · ' + t('offline'), ocShort, !!oc.online, 'openclaw');
    } catch (e) { /* chips keep last state on transient errors */ }
}
pollRuntimePresence();
setInterval(pollRuntimePresence, 15000);

// Instant icon/text chip swap on HUD toggle (inline toggleHud() calls this).
(window as unknown as Record<string, unknown>).refreshHudChips = () => { void pollRuntimePresence(); void pollOfficeStatus(); };

// === G16: live employee/provider status (Python backend, verified polling) ===
// Observed vs registry provenance preserved; stale state detected client-side;
// no invented activity — chips only show what the backend actually reported.
let officeStateReachable = false;
const esc = (s: unknown): string => String(s).replace(/[&<>"']/g, (c) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
} as Record<string, string>)[c]);
async function pollOfficeStatus() {
    try {
        const res = await fetch('/api/v1/office/state');
        if (!res.ok) throw new Error('state http ' + res.status);
        const s = await res.json();
        officeStateReachable = true;
        const box = $('officeStatusChips');
        if (!box) return;
        const stale = (Date.now() - Date.parse(s.generated_at)) > 30000;
        const lcColor = { available: '#4ade80', working: '#60a5fa', on_demand: '#fbbf24' };
        // Collapsed HUD: icon strip — one dot per employee/provider, tooltip
        // carries name · lifecycle/verdict; the "Office status" header hides.
        const compact = $('ui').classList.contains('hud-hidden');
        const staleTag = stale ? `<span style="color:#f87171;">STALE</span> ` : '';
        const header = `<span style="color:#475569;font-size:10px;">${compact ? (stale ? staleTag : '') : `${staleTag}${t('officeStatus')}`}</span>`;
        const empRows = (s.employees || []).map(e => {
            const color = lcColor[e.lifecycle] || (e.lifecycle === 'retired' ? '#6b7280' : '#9ca3af');
            const check = e.binding_verified ? ' <span style="color:#4ade80;" title="' + esc(t('bindingVerified')) + '">✓</span>' : '';
            // Collapsed: dot + name only (lifecycle = dot color, detail in tooltip)
            const icon = `<span style="color:${color};" title="${esc(e.display_name)} · ${esc(e.lifecycle)}${e.binding_verified ? ' ' + esc(t('bindingVerified')) : ''}">●</span>`;
            return compact
                ? `<span style="font-size:10px;" title="${esc(e.display_name)} · ${esc(e.lifecycle)}">${icon} ${esc(e.display_name.split(' ')[0])}${check}</span>`
                : `${icon} ${esc(e.display_name)} · ${esc(e.lifecycle)}${check}`;
        }).join('');
        const obsRows = (s.observations || []).map(o => {
            const dot = o.observed && o.observed.online ? '#4ade80' : '#6b7280';
            const verdict = o.source === 'observed-poll' && o.observed
                ? esc(o.observed.online ? t('live') : t('offline'))
                : esc(o.registry_state);  // registry-only verdict, honestly labeled
            const icon = `<span style="color:${dot};" title="[${esc(o.source)}] ${esc(o.provider_id)}: ${verdict}">●</span>`;
            return compact
                ? `<span style="font-size:10px;" title="[${esc(o.source)}] ${esc(o.provider_id)}: ${verdict}">${icon} ${esc(o.provider_id)}</span>`
                : icon + ` ${esc(o.provider_id)}: ${verdict}`;
        }).join('');
        box.innerHTML = header + empRows + obsRows;
    } catch (e) {
        if (officeStateReachable) {
            const box = $('officeStatusChips');
            if (box) box.innerHTML = `<span style="color:#9ca3af;">● status unavailable (backend unreachable)</span>`;
            officeStateReachable = false;
        }
        // never shown if the backend was never reachable: office stays as before
    }
}
pollOfficeStatus();
setInterval(pollOfficeStatus, 15000);

// Apply saved/browser language to all data-i18n elements once the DOM is parsed
applyI18n();

// G24: platform version on the HUD (public /api/version; silent if unreachable)
fetch('/api/v1/version').then(r => r.ok ? r.json() : null).then(v => {
    if (v && v.version) $('hudVersion').textContent = v.name + ' v' + v.version;
}).catch(() => null);

// === Contacts Panel Logic ===
let contactSearchTimer: ReturnType<typeof setTimeout> | null = null;

$('contactSearch').addEventListener('input', (e: Event) => {
    clearTimeout(contactSearchTimer ?? undefined);
    const term = (e.target as HTMLInputElement).value.trim();
    if (term.length < 2) {
        $('contactList').innerHTML = '<div style="padding:16px;font-size:12px;color:#6b7280;text-align:center;">Type to search contacts...</div>';
        return;
    }
    contactSearchTimer = setTimeout(() => searchContacts(term), 300);
});

async function searchContacts(term) {
    const listEl = $('contactList');
    listEl.innerHTML = '<div style="padding:16px;font-size:12px;color:#6b7280;text-align:center;">Searching...</div>';
    try {
        const res = await fetch('/api/contacts/search?q=' + encodeURIComponent(term) + '&limit=20');
        const data = await res.json();
        if (data.error) { listEl.innerHTML = '<div style="color:#ef4444;text-align:center;padding:16px;font-size:12px;">' + data.error + '</div>'; return; }
        renderContactList(data.results || []);
    } catch (e) {
        listEl.innerHTML = '<div style="color:#ef4444;text-align:center;padding:16px;font-size:12px;">Connection error</div>';
    }
}

function renderContactList(contacts) {
    const listEl = $('contactList');
    if (!contacts.length) {
        listEl.innerHTML = '<div style="padding:16px;font-size:12px;color:#6b7280;text-align:center;">No contacts found</div>';
        return;
    }
    listEl.innerHTML = contacts.map(c => {
        const email = c.emails[0] || '';
        const org = c.organizations[0] || '';
        const platformDots = ['crm','odoo','openproject','nextcloud','paperless'].map(p => {
            // We don't have platform info in search results, just show CRM dot
            return '<span style="display:inline-block;width:6px;height:6px;border-radius:50%;background:#374151;margin-right:2px;" title="' + p + '"></span>';
        }).join('');
        return '<div class="contact-item" style="padding:10px 12px;border-bottom:1px solid #1f2937;cursor:pointer;transition:background 0.2s;" onmouseover="this.style.background=\'#1f2937\'" onmouseout="this.style.background=\'transparent\'" data-id="' + c.id + '">' +
            '<div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:2px;">' +
            '<span style="font-size:12px;font-weight:bold;color:#d1d5db;">' + escapeHtml(c.displayName) + '</span>' +
            '<span style="font-size:10px;color:#4b5563;">' + platformDots + '</span>' +
            '</div>' +
            (email ? '<div style="font-size:10px;color:#6b7280;">' + escapeHtml(email) + '</div>' : '') +
            (org ? '<div style="font-size:10px;color:#4b5563;">' + escapeHtml(org) + '</div>' : '') +
            '</div>';
    }).join('');

    listEl.querySelectorAll('.contact-item').forEach(el => {
        el.addEventListener('click', () => openContact(el.dataset.id));
    });
}

async function openContact(id) {
    const detailEl = $('contactDetail');
    const listEl = $('contactList');
    detailEl.innerHTML = '<div style="padding:16px;font-size:12px;color:#6b7280;text-align:center;">' + t('loading') + '</div>';
    listEl.classList.add('hidden');
    detailEl.classList.remove('hidden');
    $('contactBackBtn').classList.remove('hidden');

    try {
        const res = await fetch('/api/contacts/' + id);
        const c = await res.json();
        if (c.error) { detailEl.innerHTML = '<div style="color:#ef4444;padding:16px;font-size:12px;">' + c.error + '</div>'; return; }

        const platformBadges = Object.entries((c.platforms || {}) as Record<string, { present: boolean; id?: string }>).map(([name, info]) => {
            const color = info.present ? '#22c55e' : '#374151';
            const label = info.present ? (name + ':' + info.id) : name + ':missing';
            return '<span style="display:inline-flex;align-items:center;gap:4px;background:' + color + '20;border:1px solid ' + color + '40;border-radius:3px;padding:2px 6px;font-size:10px;color:' + color + ';margin-right:4px;margin-bottom:2px;">' +
                '<span style="width:6px;height:6px;border-radius:50%;background:' + color + ';"></span>' + label + '</span>';
        }).join('');

        const emails = (c.emails || []).map(e =>
            '<div style="font-size:11px;color:#9ca3af;">' + escapeHtml(e.email) + ' <span style="color:#4b5563;">(' + (e.label || 'email') + ')</span></div>'
        ).join('');

        const phones = (c.phones || []).map(p =>
            '<div style="font-size:11px;color:#9ca3af;">' + escapeHtml(p.phone) + ' <span style="color:#4b5563;">(' + (p.label || 'phone') + ')</span></div>'
        ).join('');

        const orgs = (c.organizations || []).map(o =>
            '<div style="font-size:11px;color:#9ca3af;">' + escapeHtml(o.name) + '</div>'
        ).join('');

        detailEl.innerHTML =
            '<div style="padding:12px;border-bottom:1px solid #1f2937;">' +
            '<div style="font-size:14px;font-weight:bold;color:#e5e7eb;margin-bottom:4px;">' + escapeHtml(c.displayName) + '</div>' +
            '<div style="font-size:10px;color:#6b7280;margin-bottom:8px;">Source: ' + escapeHtml(c.source || 'unknown') + ' | Type: ' + escapeHtml(c.type) + '</div>' +
            '<div style="margin-bottom:8px;"><div style="font-size:10px;color:#4b5563;margin-bottom:2px;">PLATFORMS</div>' + platformBadges + '</div>' +
            (emails ? '<div style="margin-bottom:6px;"><div style="font-size:10px;color:#4b5563;margin-bottom:2px;">EMAIL</div>' + emails + '</div>' : '') +
            (phones ? '<div style="margin-bottom:6px;"><div style="font-size:10px;color:#4b5563;margin-bottom:2px;">PHONE</div>' + phones + '</div>' : '') +
            (orgs ? '<div style="margin-bottom:6px;"><div style="font-size:10px;color:#4b5563;margin-bottom:2px;">ORGANIZATIONS</div>' + orgs + '</div>' : '') +
            (c.notes ? '<div style="margin-bottom:6px;"><div style="font-size:10px;color:#4b5563;margin-bottom:2px;">NOTES</div><div style="font-size:11px;color:#9ca3af;">' + escapeHtml(c.notes) + '</div></div>' : '') +
            '</div>';

        // Load interactions
        try {
            const iRes = await fetch('/api/contacts/' + id + '/interactions');
            const iData = await iRes.json();
            if (iData.interactions && iData.interactions.length) {
                const iHtml = iData.interactions.map(i =>
                    '<div style="padding:8px 12px;border-bottom:1px solid #1f2937;">' +
                    '<div style="font-size:11px;color:#d1d5db;">' + escapeHtml(i.summary || i.type) + '</div>' +
                    '<div style="font-size:10px;color:#6b7280;">' + escapeHtml(i.date || '') + ' | ' + escapeHtml(i.type) + '</div>' +
                    (i.details ? '<div style="font-size:10px;color:#4b5563;margin-top:2px;">' + escapeHtml(i.details.substring(0, 200)) + '</div>' : '') +
                    '</div>'
                ).join('');
                detailEl.innerHTML += '<div style="padding:8px 12px;border-top:1px solid #374151;"><div style="font-size:10px;color:#4b5563;margin-bottom:4px;">INTERACTIONS (' + iData.interactions.length + ')</div></div>' + iHtml;
            }
        } catch (e) {}

    } catch (e) {
        detailEl.innerHTML = '<div style="color:#ef4444;padding:16px;font-size:12px;">Error: ' + e.message + '</div>';
    }
}

function closeContact() {
    $('contactList').classList.remove('hidden');
    $('contactDetail').classList.add('hidden');
    $('contactBackBtn').classList.add('hidden');
}

async function loadSyncStatus() {
    const bar = $('syncStatusBar');
    try {
        const res = await fetch('/api/sync/status');
        const s = await res.json();
        if (s.error) { $('syncStatusText').textContent = 'Sync: unavailable'; return; }
        const last = s.lastSync ? new Date(s.lastSync).toLocaleString('en-US', {month:'short',day:'numeric',hour:'2-digit',minute:'2-digit'}) : 'never';
        $('syncStatusText').innerHTML =
            '<span style="color:#6b7280;">CRM:' + s.crm.contacts + '</span> ' +
            '<span style="color:#6b7280;">| Odoo:' + s.mappings.odoo + '</span> ' +
            '<span style="color:#6b7280;">| OP:' + s.mappings.openproject + '</span> ' +
            '<span style="color:#6b7280;">| NC:' + s.mappings.nextcloud + '</span> ' +
            '<span style="color:#6b7280;">| PL:' + s.mappings.paperless + '</span> ' +
            '<span style="color:#4b5563;">| Last:' + last + '</span>';
    } catch (e) {
        $('syncStatusText').textContent = 'Sync: connection error';
    }
}

// Start
// G36-C4 bridge: inline onclick attributes in the markup resolve in GLOBAL
// scope (classic-script semantics); module functions are module-scoped, so the
// interaction surface is bridged explicitly (attribute conversion is a C5 step).
Object.assign(window as unknown as Record<string, unknown>, {
    toggleHud, setLang, togglePanelDock, refreshLog, clearLog,
    getNocturnalBriefing, ownerLogin, refreshEmail, closeEmail, closeContact,
});
