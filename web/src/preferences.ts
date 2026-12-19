import type { ITheme } from '@xterm/xterm';

export type ThemeId =
  | 'midnight'
  | 'dracula'
  | 'nord'
  | 'forest'
  | 'slate-light'
  | 'warm-light';

export interface UserPreferences {
  theme: ThemeId;
  uiFontSize: number;
  terminalFontSize: number;
  editorFontSize: number;
  recentHostsLimit: number;
  copyOnSelect: boolean;
  rightClickPaste: boolean;
  confirmMultilinePaste: boolean;
}

export interface ThemePreset {
  id: ThemeId;
  name: string;
  description: string;
  isLight: boolean;
  swatches: [string, string, string];
  cssVars: Record<string, string>;
  terminalTheme: ITheme;
}

export const DEFAULT_PREFERENCES: UserPreferences = {
  theme: 'midnight',
  uiFontSize: 14,
  terminalFontSize: 14,
  editorFontSize: 14,
  recentHostsLimit: 6,
  copyOnSelect: true,
  rightClickPaste: true,
  confirmMultilinePaste: true,
};

const STORAGE_KEY = 'webterm_preferences_v1';
export const PREFS_CHANGED_EVENT = 'webterm:prefs-changed';

export const THEME_PRESETS: ThemePreset[] = [
  {
    id: 'midnight',
    name: '午夜藍（預設）',
    description: '深藍黑底色搭配天空藍重點',
    isLight: false,
    swatches: ['#0d1117', '#161d27', '#38bdf8'],
    cssVars: {
      '--bg-app': '#0d1117',
      '--bg-sidebar': '#131922',
      '--bg-panel': '#161d27',
      '--bg-elevated': '#1c2432',
      '--bg-input': '#111720',
      '--bg-hover': '#222c3c',
      '--bg-active': '#1f3349',
      '--bg-term': '#0a0e14',
      '--border': '#243042',
      '--border-subtle': '#243042',
      '--border-strong': '#32435c',
      '--text-primary': '#e6edf3',
      '--text-secondary': '#9fb0c3',
      '--text-muted': '#6e8198',
      '--accent': '#38bdf8',
      '--accent-hover': '#7dd3fc',
      '--accent-text': '#062130',
      '--success': '#34d399',
      '--warning': '#fbbf24',
      '--danger': '#f87171',
      '--danger-bg': 'rgba(248, 113, 113, 0.14)',
    },
    terminalTheme: {
      background: '#0a0e14',
      foreground: '#e6edf3',
      cursor: '#38bdf8',
      selectionBackground: 'rgba(56, 189, 248, 0.3)',
      black: '#1c2432',
      red: '#f87171',
      green: '#34d399',
      yellow: '#fbbf24',
      blue: '#60a5fa',
      magenta: '#c084fc',
      cyan: '#22d3ee',
      white: '#e6edf3',
      brightBlack: '#6e8198',
      brightRed: '#fca5a5',
      brightGreen: '#6ee7b7',
      brightYellow: '#fde68a',
      brightBlue: '#93c5fd',
      brightMagenta: '#d8b4fe',
      brightCyan: '#67e8f9',
      brightWhite: '#ffffff',
    },
  },
  {
    id: 'dracula',
    name: '暮光紫 (Dracula)',
    description: '經典深紫灰搭配薰衣草紫亮點',
    isLight: false,
    swatches: ['#1e1f29', '#282a36', '#bd93f9'],
    cssVars: {
      '--bg-app': '#1e1f29',
      '--bg-sidebar': '#21222c',
      '--bg-panel': '#282a36',
      '--bg-elevated': '#303341',
      '--bg-input': '#191a21',
      '--bg-hover': '#383b4d',
      '--bg-active': '#44475a',
      '--bg-term': '#191a21',
      '--border': '#3b3e52',
      '--border-subtle': '#3b3e52',
      '--border-strong': '#515570',
      '--text-primary': '#f8f8f2',
      '--text-secondary': '#c5c8e0',
      '--text-muted': '#8a91b4',
      '--accent': '#bd93f9',
      '--accent-hover': '#d6b8ff',
      '--accent-text': '#191224',
      '--success': '#50fa7b',
      '--warning': '#f1fa8c',
      '--danger': '#ff5555',
      '--danger-bg': 'rgba(255, 85, 85, 0.16)',
    },
    terminalTheme: {
      background: '#191a21',
      foreground: '#f8f8f2',
      cursor: '#bd93f9',
      selectionBackground: 'rgba(189, 147, 249, 0.3)',
      black: '#21222c',
      red: '#ff5555',
      green: '#50fa7b',
      yellow: '#f1fa8c',
      blue: '#bd93f9',
      magenta: '#ff79c6',
      cyan: '#8be9fd',
      white: '#f8f8f2',
      brightBlack: '#6272a4',
      brightRed: '#ff6e6e',
      brightGreen: '#69ff94',
      brightYellow: '#ffffa5',
      brightBlue: '#d6acff',
      brightMagenta: '#ff92df',
      brightCyan: '#a4ffff',
      brightWhite: '#ffffff',
    },
  },
  {
    id: 'nord',
    name: '北歐霜藍 (Nord)',
    description: '柔和低疲勞極地藍灰配色',
    isLight: false,
    swatches: ['#242933', '#2e3440', '#88c0d0'],
    cssVars: {
      '--bg-app': '#242933',
      '--bg-sidebar': '#292f3b',
      '--bg-panel': '#2e3440',
      '--bg-elevated': '#3b4252',
      '--bg-input': '#242933',
      '--bg-hover': '#434c5e',
      '--bg-active': '#3d4d63',
      '--bg-term': '#1f242d',
      '--border': '#3e4656',
      '--border-subtle': '#3e4656',
      '--border-strong': '#4c566a',
      '--text-primary': '#eceff4',
      '--text-secondary': '#c8d0de',
      '--text-muted': '#8f9bb0',
      '--accent': '#88c0d0',
      '--accent-hover': '#a3d3e0',
      '--accent-text': '#18242a',
      '--success': '#a3be8c',
      '--warning': '#ebcb8b',
      '--danger': '#bf616a',
      '--danger-bg': 'rgba(191, 97, 106, 0.18)',
    },
    terminalTheme: {
      background: '#1f242d',
      foreground: '#eceff4',
      cursor: '#88c0d0',
      selectionBackground: 'rgba(136, 192, 208, 0.28)',
      black: '#3b4252',
      red: '#bf616a',
      green: '#a3be8c',
      yellow: '#ebcb8b',
      blue: '#81a1c1',
      magenta: '#b48ead',
      cyan: '#88c0d0',
      white: '#e5e9f0',
      brightBlack: '#6c7a96',
      brightRed: '#d07780',
      brightGreen: '#b5ce9f',
      brightYellow: '#f2d9a4',
      brightBlue: '#96b4d2',
      brightMagenta: '#c8a5c1',
      brightCyan: '#9dd2e0',
      brightWhite: '#ffffff',
    },
  },
  {
    id: 'forest',
    name: '深林翠綠 (Forest)',
    description: '沉穩墨綠底色搭配翡翠綠強調色',
    isLight: false,
    swatches: ['#0e1512', '#15201b', '#34d399'],
    cssVars: {
      '--bg-app': '#0e1512',
      '--bg-sidebar': '#121b17',
      '--bg-panel': '#16211c',
      '--bg-elevated': '#1d2b24',
      '--bg-input': '#0f1713',
      '--bg-hover': '#24362e',
      '--bg-active': '#1c3b30',
      '--bg-term': '#09100d',
      '--border': '#263830',
      '--border-subtle': '#263830',
      '--border-strong': '#344e43',
      '--text-primary': '#e6f2ec',
      '--text-secondary': '#9db8ac',
      '--text-muted': '#6f8c7f',
      '--accent': '#34d399',
      '--accent-hover': '#6ee7b7',
      '--accent-text': '#06261b',
      '--success': '#4ade80',
      '--warning': '#fbbf24',
      '--danger': '#f87171',
      '--danger-bg': 'rgba(248, 113, 113, 0.15)',
    },
    terminalTheme: {
      background: '#09100d',
      foreground: '#e6f2ec',
      cursor: '#34d399',
      selectionBackground: 'rgba(52, 211, 153, 0.28)',
      black: '#1d2b24',
      red: '#f87171',
      green: '#34d399',
      yellow: '#fbbf24',
      blue: '#60a5fa',
      magenta: '#c084fc',
      cyan: '#2dd4bf',
      white: '#e6f2ec',
      brightBlack: '#6f8c7f',
      brightRed: '#fca5a5',
      brightGreen: '#6ee7b7',
      brightYellow: '#fde68a',
      brightBlue: '#93c5fd',
      brightMagenta: '#d8b4fe',
      brightCyan: '#5eead4',
      brightWhite: '#ffffff',
    },
  },
  {
    id: 'slate-light',
    name: '日光清灰（淺色）',
    description: '明亮高對比淺色介面，適合白天環境',
    isLight: true,
    swatches: ['#f1f5f9', '#ffffff', '#0284c7'],
    cssVars: {
      '--bg-app': '#f1f5f9',
      '--bg-sidebar': '#e8eef5',
      '--bg-panel': '#ffffff',
      '--bg-elevated': '#f8fafc',
      '--bg-input': '#ffffff',
      '--bg-hover': '#e2e8f0',
      '--bg-active': '#dbeafe',
      '--bg-term': '#0f172a',
      '--border': '#cbd5e1',
      '--border-subtle': '#cbd5e1',
      '--border-strong': '#94a3b8',
      '--text-primary': '#0f172a',
      '--text-secondary': '#334155',
      '--text-muted': '#64748b',
      '--accent': '#0284c7',
      '--accent-hover': '#0369a1',
      '--accent-text': '#ffffff',
      '--success': '#059669',
      '--warning': '#b45309',
      '--danger': '#dc2626',
      '--danger-bg': 'rgba(220, 38, 38, 0.1)',
    },
    terminalTheme: {
      background: '#0f172a',
      foreground: '#f1f5f9',
      cursor: '#38bdf8',
      selectionBackground: 'rgba(56, 189, 248, 0.35)',
      black: '#1e293b',
      red: '#f87171',
      green: '#34d399',
      yellow: '#fbbf24',
      blue: '#60a5fa',
      magenta: '#c084fc',
      cyan: '#22d3ee',
      white: '#f1f5f9',
      brightBlack: '#64748b',
      brightRed: '#fca5a5',
      brightGreen: '#6ee7b7',
      brightYellow: '#fde68a',
      brightBlue: '#93c5fd',
      brightMagenta: '#d8b4fe',
      brightCyan: '#67e8f9',
      brightWhite: '#ffffff',
    },
  },
  {
    id: 'warm-light',
    name: '暖紙護眼（淺色）',
    description: '溫潤米白底色降低藍光刺眼感',
    isLight: true,
    swatches: ['#f6f2e9', '#fffdf8', '#c2410c'],
    cssVars: {
      '--bg-app': '#f6f2e9',
      '--bg-sidebar': '#efe9dc',
      '--bg-panel': '#fffdf8',
      '--bg-elevated': '#f8f4eb',
      '--bg-input': '#fffdf8',
      '--bg-hover': '#e7dfd0',
      '--bg-active': '#f3e1cc',
      '--bg-term': '#1e1b18',
      '--border': '#d6cbb8',
      '--border-subtle': '#d6cbb8',
      '--border-strong': '#b8a991',
      '--text-primary': '#29221a',
      '--text-secondary': '#574a3a',
      '--text-muted': '#7a6c5a',
      '--accent': '#c2410c',
      '--accent-hover': '#9a3412',
      '--accent-text': '#ffffff',
      '--success': '#15803d',
      '--warning': '#a16207',
      '--danger': '#b91c1c',
      '--danger-bg': 'rgba(185, 28, 28, 0.1)',
    },
    terminalTheme: {
      background: '#1e1b18',
      foreground: '#f5efe6',
      cursor: '#f59e0b',
      selectionBackground: 'rgba(245, 158, 11, 0.3)',
      black: '#2f2924',
      red: '#f87171',
      green: '#4ade80',
      yellow: '#fbbf24',
      blue: '#60a5fa',
      magenta: '#e879f9',
      cyan: '#2dd4bf',
      white: '#f5efe6',
      brightBlack: '#8c7e70',
      brightRed: '#fca5a5',
      brightGreen: '#86efac',
      brightYellow: '#fde68a',
      brightBlue: '#93c5fd',
      brightMagenta: '#f0abfc',
      brightCyan: '#5eead4',
      brightWhite: '#ffffff',
    },
  },
];

export function getThemePreset(id: ThemeId): ThemePreset {
  return THEME_PRESETS.find((t) => t.id === id) ?? THEME_PRESETS[0];
}

function clamp(val: number, min: number, max: number, fallback: number): number {
  if (!Number.isFinite(val)) return fallback;
  return Math.min(max, Math.max(min, Math.round(val)));
}

export function normalizePreferences(
  parsed: Partial<UserPreferences> | Record<string, unknown> | null | undefined
): UserPreferences {
  if (!parsed || typeof parsed !== 'object') return { ...DEFAULT_PREFERENCES };
  const p = parsed as Partial<UserPreferences>;
  const validTheme = THEME_PRESETS.some((t) => t.id === p.theme)
    ? (p.theme as ThemeId)
    : DEFAULT_PREFERENCES.theme;
  return {
    theme: validTheme,
    uiFontSize: clamp(
      Number(p.uiFontSize),
      12,
      18,
      DEFAULT_PREFERENCES.uiFontSize
    ),
    terminalFontSize: clamp(
      Number(p.terminalFontSize),
      11,
      22,
      DEFAULT_PREFERENCES.terminalFontSize
    ),
    editorFontSize: clamp(
      Number(p.editorFontSize),
      11,
      22,
      DEFAULT_PREFERENCES.editorFontSize
    ),
    recentHostsLimit: clamp(
      Number(p.recentHostsLimit),
      0,
      24,
      DEFAULT_PREFERENCES.recentHostsLimit
    ),
    copyOnSelect:
      typeof p.copyOnSelect === 'boolean'
        ? p.copyOnSelect
        : DEFAULT_PREFERENCES.copyOnSelect,
    rightClickPaste:
      typeof p.rightClickPaste === 'boolean'
        ? p.rightClickPaste
        : DEFAULT_PREFERENCES.rightClickPaste,
    confirmMultilinePaste:
      typeof p.confirmMultilinePaste === 'boolean'
        ? p.confirmMultilinePaste
        : DEFAULT_PREFERENCES.confirmMultilinePaste,
  };
}

export function loadPreferences(): UserPreferences {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return { ...DEFAULT_PREFERENCES };
    return normalizePreferences(JSON.parse(raw) as Partial<UserPreferences>);
  } catch {
    return { ...DEFAULT_PREFERENCES };
  }
}

export function applyPreferences(prefs: UserPreferences): void {
  const root = document.documentElement;
  const preset = getThemePreset(prefs.theme);

  root.style.colorScheme = preset.isLight ? 'light' : 'dark';
  root.dataset.theme = preset.id;
  root.style.setProperty('--ui-font-size', `${prefs.uiFontSize}px`);
  root.style.fontSize = `${prefs.uiFontSize}px`;

  for (const [key, value] of Object.entries(preset.cssVars)) {
    root.style.setProperty(key, value);
  }
}

export function savePreferences(prefs: UserPreferences): void {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(prefs));
  } catch {
    // ignore storage quota errors
  }
  applyPreferences(prefs);
  window.dispatchEvent(new CustomEvent<UserPreferences>(PREFS_CHANGED_EVENT, { detail: prefs }));
}
