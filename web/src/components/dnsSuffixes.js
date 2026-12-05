// Суффикс-лист антиподмены: общий источник для строки DnsAntipoison и
// подвкладки «Списки» (DnsSuffixLists). В конфиге поле dns_antipoison_suffixes —
// массив строк (ручной список); пока он не задан, бэкенд использует встроенный
// набор. Заложено на будущее: go-агент добавит у каждого домена источник
// ('builtin' | 'server' | 'manual') — элементы-объекты читаем уже сейчас.

export const DEFAULT_SUFFIXES = [
  'youtube.com',
  'googlevideo.com',
  'youtubei.googleapis.com',
  'youtube-nocookie.com',
];

export const SUFFIX_SOURCES = ['builtin', 'server', 'manual'];

// Домен-суффикс: метки из букв/цифр/дефисов, хотя бы две метки (точка обязательна).
const SUFFIX_RE = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$/;

export function isValidSuffix(s) {
  return SUFFIX_RE.test(String(s || '').trim().toLowerCase());
}

// Один элемент списка → { value, source }. Строка (нынешний формат конфига) —
// ручной домен; объект с полем source (будущий формат от бэкенда) — как прислан.
export function normSuffixEntry(item) {
  if (item && typeof item === 'object') {
    const value = String(item.value ?? item.suffix ?? item.domain ?? '').trim().toLowerCase();
    const src = String(item.source || '');
    return { value, source: SUFFIX_SOURCES.includes(src) ? src : 'manual' };
  }
  return { value: String(item ?? '').trim().toLowerCase(), source: 'manual' };
}

// Развёрнутый список записей: конфиг-массив либо встроенный набор.
export function suffixEntries(cfg) {
  const arr = Array.isArray(cfg?.antipoison_suffixes) ? cfg.antipoison_suffixes : null;
  if (!arr || arr.length === 0) {
    return DEFAULT_SUFFIXES.map((v) => ({ value: v, source: 'builtin' }));
  }
  return arr.map(normSuffixEntry).filter((e) => e.value);
}
