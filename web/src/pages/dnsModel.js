// Модель апстримов локального резолвера для вкладки DNS.
// Бэкенд присылает либо новый пул `pool: [{server, doh, ok, last_ms}]`
// (мультиапстрим: активные апстримы опрашиваются одновременно, приоритет DoH),
// либо легаси-список `upstreams: [{addr, type, alive, rtt_ms, last_error, active}]`.
// Обе формы сводятся к одному виду строк для списка и строки-сводки.

const hostOf = (addr) => {
  try {
    return new URL(addr).host || addr;
  } catch {
    return addr;
  }
};

export function buildUpstreamRows(proxy, resolveName) {
  if (!proxy) return [];
  const pool = Array.isArray(proxy.pool) ? proxy.pool : null;
  const src = pool
    ? pool.map((p, i) => ({
        key: 'pool|' + String(p?.server || i),
        addr: String(p?.server || ''),
        type: p?.doh === true ? 'doh' : p?.type === 'dot' ? 'dot' : 'plain',
        alive: p?.ok === true,
        rtt_ms: Number(p?.last_ms) || 0,
        err: String(p?.err || p?.error || p?.last_error || ''),
        active: p?.active === true,
      }))
    : (Array.isArray(proxy.upstreams) ? proxy.upstreams : []).map((u, i) => ({
        key: String(u?.type || 'plain') + '|' + String(u?.addr || i),
        addr: String(u?.addr || ''),
        type: u?.type === 'dot' ? 'dot' : u?.type === 'doh' ? 'doh' : 'plain',
        alive: u?.alive === true,
        rtt_ms: Number(u?.rtt_ms) || 0,
        err: String(u?.last_error || ''),
        active: u?.active === true,
      }));
  return src.map((r) => {
    const name = resolveName ? String(resolveName(r)) : '';
    const known = !!name && name !== r.addr;
    return {
      ...r,
      name,
      // Показываем адрес один раз: известное имя — адрес в тултипе,
      // незнакомое (DoH-шаблон) — хост из URL вместо полного адреса.
      display: known ? name : (r.type === 'doh' ? hostOf(r.addr) : r.addr),
      showAddr: known,
    };
  });
}

export function upstreamStat(rows) {
  const list = Array.isArray(rows) ? rows : [];
  const okRows = list.filter((r) => r.alive);
  const withMs = okRows.filter((r) => r.rtt_ms > 0);
  return {
    total: list.length,
    ok: okRows.length,
    best: withMs.length ? Math.min(...withMs.map((r) => r.rtt_ms)) : 0,
    dohOk: okRows.some((r) => r.type === 'doh'),
  };
}
