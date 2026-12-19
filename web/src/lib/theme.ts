export type ThemeMode = 'system' | 'light' | 'dark';

const MODE_KEY = 'air_theme_mode';
const LEGACY_KEY = 'air_theme';

function isThemeMode(value: string | null): value is ThemeMode {
  return value === 'system' || value === 'light' || value === 'dark';
}

export function getThemeMode(): ThemeMode {
  if (typeof window === 'undefined') return 'system';
  try {
    const stored = localStorage.getItem(MODE_KEY);
    if (isThemeMode(stored)) return stored;
    const legacy = localStorage.getItem(LEGACY_KEY);
    if (legacy === 'dark') return 'dark';
    if (legacy === 'light') return 'light';
  } catch {
    // ignore storage failures
  }
  return 'system';
}

export function systemPrefersDark(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false;
  return window.matchMedia('(prefers-color-scheme: dark)').matches;
}

export function resolveThemeDark(mode: ThemeMode): boolean {
  if (mode === 'dark') return true;
  if (mode === 'light') return false;
  return systemPrefersDark();
}

export function applyThemeMode(mode: ThemeMode) {
  if (typeof window === 'undefined') return;
  const dark = resolveThemeDark(mode);
  document.documentElement.classList.toggle('dark', dark);
  try {
    localStorage.setItem(MODE_KEY, mode);
    localStorage.setItem(LEGACY_KEY, dark ? 'dark' : 'light');
  } catch {
    // ignore storage failures
  }
}

export function setThemeMode(mode: ThemeMode) {
  applyThemeMode(mode);
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent<ThemeMode>('air-theme-change', { detail: mode }));
  }
}

export function subscribeThemeMode(listener: (mode: ThemeMode) => void): () => void {
  if (typeof window === 'undefined') return () => {};
  const onCustom = () => listener(getThemeMode());
  const onStorage = (event: StorageEvent) => {
    if (event.key === MODE_KEY || event.key === LEGACY_KEY) listener(getThemeMode());
  };
  window.addEventListener('air-theme-change', onCustom);
  window.addEventListener('storage', onStorage);
  return () => {
    window.removeEventListener('air-theme-change', onCustom);
    window.removeEventListener('storage', onStorage);
  };
}
