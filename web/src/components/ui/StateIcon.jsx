// Единый набор анимированных иконок состояния (штрих 2, сетка 24×24).
// state: on | off | busy | error; для замка — locked | unlocked.
// Анимации — styles/state-icons.css; глушатся prefers-reduced-motion.
const ART = {
  shield: () => (
    <svg viewBox="0 0 24 24">
      <path className="si-main" d="M12 2.7 4.9 5.5v5.8c0 4.5 2.9 8.6 7.1 9.8 4.2-1.2 7.1-5.3 7.1-9.8V5.5z" />
      <path className="si-check" d="m8.8 11.9 2.2 2.2 4.4-4.5" />
    </svg>
  ),
  globe: () => (
    <svg viewBox="0 0 24 24">
      <circle className="si-main" cx="12" cy="12" r="8.6" />
      <ellipse className="si-globe-spin" cx="12" cy="12" rx="4" ry="8.6" />
      <path className="si-main" d="M3.4 12h17.2M4.7 7.4h14.6M4.7 16.6h14.6" />
    </svg>
  ),
  server: () => (
    <svg viewBox="0 0 24 24">
      <rect className="si-main" x="4" y="4.4" width="16" height="6.2" rx="1.8" />
      <rect className="si-main" x="4" y="13.4" width="16" height="6.2" rx="1.8" />
      <circle className="si-led si-led-a" cx="7.4" cy="7.5" r="1" />
      <circle className="si-led si-led-b" cx="7.4" cy="16.5" r="1" />
      <path className="si-main" d="M11.6 7.5h5M11.6 16.5h5" />
    </svg>
  ),
  lock: () => (
    <svg viewBox="0 0 24 24">
      <rect className="si-lock-body" x="5" y="10.6" width="14" height="9.6" rx="2.6" />
      <path className="si-lock-shackle" d="M8.6 10.6V7.6a3.4 3.4 0 0 1 6.8 0v3" />
      <path className="si-lock-hole" d="M12 14.4v2.2" />
    </svg>
  ),
  power: () => (
    <svg viewBox="0 0 24 24">
      <path className="si-power-stem" d="M12 2.6v8.4" />
      <path className="si-power-ring" d="M7.7 5.9a8 8 0 1 0 8.6 0" />
    </svg>
  ),
  wifi: () => (
    <svg viewBox="0 0 24 24">
      <path className="si-wifi si-wifi-1" d="M3.6 8.9a12 12 0 0 1 16.8 0" />
      <path className="si-wifi si-wifi-2" d="M6.8 12.3a7.4 7.4 0 0 1 10.4 0" />
      <path className="si-wifi si-wifi-3" d="M9.9 15.7a3.2 3.2 0 0 1 4.2 0" />
      <circle className="si-wifi-dot" cx="12" cy="18.7" r="1.15" />
    </svg>
  ),
};

export default function StateIcon({ name, state = 'off', size = 22, className = '' }) {
  const normalized = name === 'lock' && state !== 'locked' && state !== 'busy'
    ? 'unlocked'
    : state;
  const cls = ['state-ico', 'state-ico-' + name, className].filter(Boolean).join(' ');
  return (
    <span
      className={cls}
      data-state={normalized}
      style={{ '--si-size': size + 'px' }}
      aria-hidden="true"
    >
      {ART[name]?.()}
    </span>
  );
}
