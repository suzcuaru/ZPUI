import React, { useEffect, useState } from 'react';
import ReactDOM from 'react-dom/client';
import { I18nProvider, useT } from './i18n';
import { ToastProvider } from './context/ToastContext';
import { ConfirmProvider } from './components/ui/ConfirmDialog';
import SmartPanel from './components/zapret/SmartPanel';
import './styles/index.css';
import './styles/devsmart.css';

// DEV-ONLY вход стенда devsmart.html: SmartPanel на моке API (без Wails).
// Панель управления (сценарий / тема / язык / движок) — служебная, для
// скриншотов скрывается кнопкой или клавишей H. В прод не собирается.

const SCENARIO_LABELS = {
  applied: 'applied — применено',
  other: 'other — служба на другой стратегии',
  service: 'service — служба не установлена',
  stale: 'stale — файл устарел',
  missing: 'missing — файла нет',
  mismatch: 'mismatch — расхождение аргументов',
  engine: 'engine — нет движка',
  applying: 'applying — переустанавливается',
  nopassport: 'nopassport — паспорт null',
  legacy: 'legacy — старый бэкенд (v5, без passport/files)',
  tune: 'tune — применено + тюнер работает',
};

function Stand() {
  const { changeLang } = useT();
  const [scenario, setScenario] = useState(() => {
    const s = new URLSearchParams(location.search).get('s');
    return s && SCENARIO_LABELS[s] ? s : (localStorage.getItem('devsmart-scenario') || 'other');
  });
  const [theme, setTheme] = useState(() => document.documentElement.getAttribute('data-theme') || 'dark');
  const [lang, setLang] = useState(() => localStorage.getItem('zpui-lang') === 'en' ? 'en' : 'ru');
  const [zRun, setZRun] = useState(true);
  const [hidden, setHidden] = useState(() => new URLSearchParams(location.search).has('clean'));

  useEffect(() => {
    const onKey = (e) => {
      if (e.key === 'h' || e.key === 'H' || e.key === 'р' || e.key === 'Р') setHidden((v) => !v);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  useEffect(() => {
    const url = new URL(location.href);
    url.searchParams.set('s', scenario);
    history.replaceState(null, '', url);
  }, [scenario]);

  const switchScenario = (s) => {
    setScenario(s);
    // Сценарий живёт в моке на стороне window.go — перезагрузка страницы
    // пересобирает снимок с нуля (порядок хуков панели не ломаем).
    localStorage.setItem('devsmart-scenario', s);
    setTimeout(() => location.reload(), 30);
  };

  const switchTheme = () => {
    const next = theme === 'dark' ? 'light' : 'dark';
    setTheme(next);
    document.documentElement.setAttribute('data-theme', next);
    localStorage.setItem('zpui-theme', next);
  };

  const switchLang = () => {
    const next = lang === 'ru' ? 'en' : 'ru';
    setLang(next);
    changeLang(next);
  };

  if (hidden) {
    return (
      <div className="devsmart-frame">
        <SmartPanel status={undefined} zRun={zRun} />
      </div>
    );
  }

  return (
    <>
      <div className="devsmart-bar">
        <span className="devsmart-brand">devsmart</span>
        <select
          className="devsmart-select"
          value={scenario}
          onChange={(e) => switchScenario(e.target.value)}
          aria-label="scenario"
        >
          {Object.entries(SCENARIO_LABELS).map(([k, label]) => (
            <option key={k} value={k}>{label}</option>
          ))}
        </select>
        <label className="devsmart-check">
          <input type="checkbox" checked={zRun} onChange={(e) => setZRun(e.target.checked)} />
          движок
        </label>
        <button className="devsmart-btn" onClick={switchTheme}>{theme === 'dark' ? 'светлая' : 'тёмная'}</button>
        <button className="devsmart-btn" onClick={switchLang}>{lang === 'ru' ? 'EN' : 'RU'}</button>
        <button className="devsmart-btn" onClick={() => setHidden(true)} title="H">скрыть</button>
      </div>
      <div className="devsmart-frame">
        <SmartPanel status={undefined} zRun={zRun} />
      </div>
    </>
  );
}

ReactDOM.createRoot(document.getElementById('root')).render(
  <I18nProvider>
    <ToastProvider value={() => {}}>
      <ConfirmProvider>
        <Stand />
      </ConfirmProvider>
    </ToastProvider>
  </I18nProvider>
);
