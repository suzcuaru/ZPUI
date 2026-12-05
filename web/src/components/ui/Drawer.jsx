import { useRef } from 'react';
import { X } from 'lucide-react';
import { useT } from '../../i18n';
import useDialogA11y from '../../hooks/useDialogA11y';
import { OverlayPortal } from './Modal';

// Drawer — общий каркас боковых выезжающих панелей (паттерн LogDrawer:
// lg-overlay + lg-drawer, портал в «окно приложения»). API повторяет Modal
// (title/icon/tone/titleExtra/footer/children), чтобы контент переносился
// 1:1 — модалки кешей, MCP и плагина переезжают сменой обёртки.
// Панель держится смонтированной (как у LogDrawer): закрытие — слайд +
// visibility, состояние контента живёт между открытиями.
// width — ширина панели в px (по умолчанию 460: уже лог-панели, шире sm-модалок).
export default function Drawer({
  open,
  onClose,
  title,
  icon,
  tone = 'accent',
  titleExtra,
  footer,
  width,
  children,
}) {
  const { t } = useT();
  // Фокус после слайда (280мс) — как в LogDrawer: панель ещё за translateX.
  const panelRef = useDialogA11y({ open, onClose, closable: true, focusDelay: 280 });
  // Ссылки на футер/тайтл-экстру для снапшота при слайде не нужны: контент
  // живой, как у LogDrawer — панель уезжает с актуальным состоянием.
  const bodyRef = useRef(null);

  return (
    <OverlayPortal>
      <div className={'lg-overlay' + (open ? ' open' : '')} onClick={onClose} />
      <div
        ref={panelRef}
        className={'lg-drawer' + (open ? ' open' : '')}
        role="dialog"
        aria-modal="true"
        aria-label={title}
        aria-hidden={!open}
        tabIndex={-1}
        style={width ? { width, minWidth: 0 } : undefined}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="lg-head">
          {icon && <span className={'modal-icon tone-' + tone}>{icon}</span>}
          <span className="lg-head-title">
            {title}
            {titleExtra && <span className="modal-title-extra">{titleExtra}</span>}
          </span>
          <div className="lg-spacer" />
          <button className="modal-close" data-sound="off" onClick={onClose} aria-label={t('common.close')}>
            <X size={16} strokeWidth={1.5} />
          </button>
        </div>
        <div className="lg-body dwr-body" ref={bodyRef}>{children}</div>
        {footer && <div className="dwr-footer">{footer}</div>}
      </div>
    </OverlayPortal>
  );
}
