// Общий контракт «Параметров» SMART: служебные ключи снимка и группировка
// по доменам (спека 06.12 R3). Используется SmartPanel (редактор) и
// TuneModal (дифф «было → стало») — один источник, без циклов импорта.

export const SMART_META_KEYS = new Set(['version', 'hash']);

export const SMART_PARAM_GROUPS = [
  { id: 'youtube', keys: ['googlevideo_recipe', 'googlevideo_repeats', 'youtube_web_recipe', 'youtube_repeats'] },
  { id: 'discord', keys: ['blob_discord_fake', 'blob_game_fake'] },
  { id: 'general', keys: ['blob_quic_fake', 'blob_http_fake', 'disorder_positions', 'freeze_probe'] },
];

// «Параметры» по группам: известные ключи — по SMART_PARAM_GROUPS, остальные —
// в «Прочее» в порядке снимка. Пустые группы не возвращаются.
export function groupedSmartParams(config) {
  if (!config) return [];
  const known = new Set(SMART_PARAM_GROUPS.flatMap((g) => g.keys));
  const rest = Object.keys(config).filter(
    (k) => !SMART_META_KEYS.has(k) && !known.has(k) && typeof config[k] !== 'object'
  );
  const groups = SMART_PARAM_GROUPS.map((g) => ({
    id: g.id,
    names: g.keys.filter((k) => k in config && typeof config[k] !== 'object'),
  }));
  if (rest.length) groups.push({ id: 'other', names: rest });
  return groups.filter((g) => g.names.length > 0);
}
