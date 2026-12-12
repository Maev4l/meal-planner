/* eslint-disable react-refresh/only-export-components */
import { createContext, useContext, useState, useCallback, useRef, useEffect } from 'react';
import Icon from '../Icon';

const ToastContext = createContext(null);
export const useToast = () => useContext(ToastContext);

// Variant → border/text color + leading icon. Unknown/omitted type = neutral (no icon).
const VARIANTS = {
  success: { className: 'border-sage/40 text-sage', icon: 'check' },
  error: { className: 'border-red/50 text-red', icon: 'info' },
};
const NEUTRAL = { className: 'border-line text-chalk', icon: null };

export const ToastProvider = ({ children }) => {
  const [toast, setToast] = useState(null); // { text, type } | null
  const timerRef = useRef(null);
  // Each toast owns the dismiss timer. Without clearing the previous one, a second
  // toast inherited the first's remaining time and vanished early.
  const show = useCallback((message, type) => {
    clearTimeout(timerRef.current);
    setToast({ text: message, type });
    timerRef.current = setTimeout(() => setToast(null), 2400);
  }, []);
  useEffect(() => () => clearTimeout(timerRef.current), []);
  const variant = (toast && VARIANTS[toast.type]) || NEUTRAL;
  return (
    <ToastContext.Provider value={show}>
      {children}
      {toast && (
        // Announced to assistive tech: every save and every failure was previously
        // silent. Errors interrupt (`alert`), confirmations wait their turn (`status`).
        // Taps pass through: it has no controls of its own, and it can sit over a field
        // in an open sheet, where it swallowed the tap meant to focus that field.
        <div
          role={toast.type === 'error' ? 'alert' : 'status'}
          aria-live={toast.type === 'error' ? 'assertive' : 'polite'}
          className={`pointer-events-none fixed left-1/2 -translate-x-1/2 bottom-[calc(96px+env(safe-area-inset-bottom))] z-50 px-4 py-2.5 rounded-full bg-slate-2 border text-[13px] shadow-[0_18px_44px_-12px_rgba(0,0,0,0.7)] flex items-center gap-2 ${variant.className}`}
        >
          {variant.icon && <Icon name={variant.icon} className="w-4 h-4" />}
          {toast.text}
        </div>
      )}
    </ToastContext.Provider>
  );
};
