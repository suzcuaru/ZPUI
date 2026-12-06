// Единая тональность баллов (пороги 80/60). Используется SmartPanel,
// StrategiesTab и wherever показывается числовой балл.
export function scoreTone(v) {
  return v >= 80 ? 'ok' : v >= 60 ? 'warn' : 'bad';
}

// CSS-алиас для утилит, чьи классы названы по variant'ам дизайн-системы
// (success/warning/danger — stip-bar b-*, stip-grade c-* и т.п.).
export function scoreToneCss(v) {
  const tone = scoreTone(v);
  return tone === 'ok' ? 'success' : tone === 'warn' ? 'warning' : 'danger';
}
