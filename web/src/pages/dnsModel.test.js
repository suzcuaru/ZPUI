import { describe, it, expect } from 'vitest';
import { buildUpstreamRows, upstreamStat } from './dnsModel';

// Строки пула апстримов резолвера: новый pool мультиапстрима
// (race всех активных, приоритет DoH) с graceful fallback на легаси
// upstreams; адрес в строке списка показывается один раз (без дублей).

describe('buildUpstreamRows', () => {
  it('строит строки из пула мультиапстрима', () => {
    const rows = buildUpstreamRows({
      running: true,
      pool: [
        { server: 'https://dns.google/dns-query', doh: true, ok: true, last_ms: 12 },
        { server: '8.8.8.8', ok: false, last_ms: 0 },
      ],
    });
    expect(rows).toHaveLength(2);
    expect(rows[0]).toMatchObject({ addr: 'https://dns.google/dns-query', type: 'doh', alive: true, rtt_ms: 12, active: false });
    expect(rows[1]).toMatchObject({ addr: '8.8.8.8', type: 'plain', alive: false, rtt_ms: 0 });
  });

  it('без пула падает на легаси upstreams (active/last_error сохраняются)', () => {
    const rows = buildUpstreamRows({
      running: true,
      upstreams: [
        { id: 'provider:adguard', addr: '94.140.14.14', type: 'plain', alive: true, rtt_ms: 34, last_error: '', active: true },
        { id: 'custom:abc', addr: 'dns.quad9.net', type: 'dot', alive: false, rtt_ms: 0, last_error: 'timeout', active: false },
      ],
    });
    expect(rows).toHaveLength(2);
    expect(rows[0]).toMatchObject({ addr: '94.140.14.14', type: 'plain', alive: true, rtt_ms: 34, active: true, err: '' });
    expect(rows[1]).toMatchObject({ addr: 'dns.quad9.net', type: 'dot', alive: false, err: 'timeout' });
    expect(rows[1].key).toBe('dot|dns.quad9.net');
  });

  it('не показывает адрес дважды: неизвестный DoH-шаблон → хост из URL', () => {
    const rows = buildUpstreamRows(
      { running: true, upstreams: [{ id: '', addr: 'https://dns.google/dns-query', type: 'doh', alive: true, rtt_ms: 9, last_error: '', active: false }] },
      (r) => r.addr
    );
    expect(rows[0].showAddr).toBe(false);
    expect(rows[0].display).toBe('dns.google');
    expect(rows[0].display).not.toBe('https://dns.google/dns-query');
  });

  it('известное имя заменяет адрес, адрес остаётся в данных строки', () => {
    const rows = buildUpstreamRows(
      { running: true, upstreams: [{ id: '', addr: '127.0.0.1', type: 'plain', alive: true, rtt_ms: 1, last_error: '', active: true }] },
      () => 'ZPUI · локальный DNS'
    );
    expect(rows[0].showAddr).toBe(true);
    expect(rows[0].display).toBe('ZPUI · локальный DNS');
    expect(rows[0].addr).toBe('127.0.0.1');
  });

  it('некорректный ввод не роняет страницу', () => {
    expect(buildUpstreamRows(null)).toEqual([]);
    expect(buildUpstreamRows({})).toEqual([]);
    expect(buildUpstreamRows({ upstreams: 'junk' })).toEqual([]);
    expect(buildUpstreamRows({ pool: [{}] })[0].addr).toBe('');
  });
});

describe('upstreamStat', () => {
  it('считает живые апстримы и лучшую задержку только среди живых', () => {
    const rows = [
      { addr: 'a', type: 'doh', alive: true, rtt_ms: 40 },
      { addr: 'b', type: 'plain', alive: true, rtt_ms: 12 },
      { addr: 'c', type: 'plain', alive: false, rtt_ms: 0 },
      { addr: 'd', type: 'dot', alive: true, rtt_ms: 0 },
    ];
    expect(upstreamStat(rows)).toEqual({ total: 4, ok: 3, best: 12, dohOk: true });
  });

  it('пустой и мёртвый пул: best=0, dohOk=false', () => {
    expect(upstreamStat([])).toEqual({ total: 0, ok: 0, best: 0, dohOk: false });
    expect(upstreamStat([{ addr: 'a', type: 'doh', alive: false, rtt_ms: 5 }]))
      .toEqual({ total: 1, ok: 0, best: 0, dohOk: false });
  });
});
