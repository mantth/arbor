import { Fragment, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Check, ChevronDown } from 'lucide-react';
import type { CSSProperties } from 'react';

export interface PopupSelectOption {
  value: string;
  label: string;
  title?: string;
  disabled?: boolean;
  group?: string;
}

interface Props {
  value: string;
  options: PopupSelectOption[];
  onChange: (value: string) => void;
  ariaLabel: string;
  title?: string;
  disabled?: boolean;
  placeholder?: string;
  className?: string;
  menuClassName?: string;
  align?: 'left' | 'right';
  placement?: 'auto' | 'up' | 'down';
  minMenuWidth?: number;
}

export function PopupSelect({
  value,
  options,
  onChange,
  ariaLabel,
  title,
  disabled = false,
  placeholder,
  className = '',
  menuClassName = '',
  align = 'left',
  placement = 'auto',
  minMenuWidth = 176,
}: Props) {
  const triggerRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [menuStyle, setMenuStyle] = useState<CSSProperties | null>(null);

  const selected = options.find((option) => option.value === value);
  const displayLabel = selected?.label ?? placeholder ?? value;

  const updatePosition = () => {
    const trigger = triggerRef.current;
    if (!trigger) return;
    const rect = trigger.getBoundingClientRect();
    const width = Math.min(
      Math.max(rect.width, minMenuWidth),
      Math.max(minMenuWidth, window.innerWidth - 16),
    );
    const spaceBelow = window.innerHeight - rect.bottom;
    const spaceAbove = rect.top;
    const opensUp =
      placement === 'up' ||
      (placement === 'auto' && spaceBelow < 240 && spaceAbove > spaceBelow);
    const available = Math.max(120, (opensUp ? spaceAbove : spaceBelow) - 16);
    const maxHeight = Math.min(320, available);
    const left = Math.max(
      8,
      Math.min(
        align === 'right' ? rect.right - width : rect.left,
        window.innerWidth - width - 8,
      ),
    );

    setMenuStyle(
      opensUp
        ? {
            left,
            width,
            maxHeight,
            bottom: window.innerHeight - rect.top + 6,
          }
        : {
            left,
            width,
            maxHeight,
            top: rect.bottom + 6,
          },
    );
  };

  useLayoutEffect(() => {
    if (!open) {
      setMenuStyle(null);
      return;
    }
    updatePosition();
    const frame = window.requestAnimationFrame(updatePosition);
    return () => window.cancelAnimationFrame(frame);
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const handlePointerDown = (event: PointerEvent) => {
      const target = event.target as Node;
      if (triggerRef.current?.contains(target) || menuRef.current?.contains(target)) return;
      setOpen(false);
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setOpen(false);
        triggerRef.current?.focus({ preventScroll: true });
      }
    };
    const handleReposition = () => updatePosition();

    document.addEventListener('pointerdown', handlePointerDown, true);
    document.addEventListener('keydown', handleKeyDown);
    window.addEventListener('resize', handleReposition);
    window.addEventListener('scroll', handleReposition, true);
    return () => {
      document.removeEventListener('pointerdown', handlePointerDown, true);
      document.removeEventListener('keydown', handleKeyDown);
      window.removeEventListener('resize', handleReposition);
      window.removeEventListener('scroll', handleReposition, true);
    };
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const frame = window.requestAnimationFrame(() => {
      const option =
        menuRef.current?.querySelector<HTMLButtonElement>('[data-selected="true"]') ||
        menuRef.current?.querySelector<HTMLButtonElement>(
          '[role="option"]:not(:disabled)',
        );
      option?.focus();
    });
    return () => window.cancelAnimationFrame(frame);
  }, [open]);

  const menu = open
    ? createPortal(
        <div
          ref={menuRef}
          role="listbox"
          aria-label={ariaLabel}
          style={menuStyle ?? { visibility: 'hidden' }}
          className={`fixed z-[100] overflow-y-auto overscroll-contain rounded-xl border border-transparent bg-white p-1 shadow-[0_16px_44px_-20px_rgba(0,0,0,0.24)] dark:bg-slate-900 ${menuClassName}`}
        >
          {options.map((option, index) => {
            const showGroup =
              Boolean(option.group) && option.group !== options[index - 1]?.group;
            const isSelected = option.value === value;
            return (
              <Fragment key={option.value}>
                {showGroup && (
                  <div className="px-2.5 pb-1 pt-2 text-[10px] font-semibold uppercase tracking-wide text-slate-400 dark:text-slate-500">
                    {option.group}
                  </div>
                )}
                <button
                  type="button"
                  role="option"
                  aria-selected={isSelected}
                  data-selected={isSelected ? 'true' : undefined}
                  disabled={option.disabled}
                  title={option.title || option.label}
                  onClick={() => {
                    if (option.disabled) return;
                    onChange(option.value);
                    setOpen(false);
                    triggerRef.current?.focus({ preventScroll: true });
                  }}
                  className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs transition ${
                    isSelected
                      ? 'bg-indigo-50 font-medium text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300'
                      : 'text-slate-600 hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-slate-800'
                  } disabled:cursor-not-allowed disabled:opacity-40`}
                >
                  <span className="min-w-0 flex-1 truncate">{option.label}</span>
                  {isSelected && <Check className="h-3 w-3 shrink-0" />}
                </button>
              </Fragment>
            );
          })}
        </div>,
        document.body,
      )
    : null;

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        disabled={disabled}
        aria-label={ariaLabel}
        aria-haspopup="listbox"
        aria-expanded={open}
        title={title || displayLabel}
        onClick={() => setOpen((current) => !current)}
        onKeyDown={(event) => {
          if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
            event.preventDefault();
            setOpen(true);
          }
        }}
        className={`inline-flex min-w-0 items-center justify-between gap-2 text-left outline-none transition disabled:cursor-not-allowed disabled:opacity-50 ${className}`}
      >
        <span className="min-w-0 flex-1 truncate">{displayLabel}</span>
        <ChevronDown
          className={`h-3 w-3 shrink-0 text-slate-400 transition-transform ${
            open ? 'rotate-180' : ''
          }`}
        />
      </button>
      {menu}
    </>
  );
}
