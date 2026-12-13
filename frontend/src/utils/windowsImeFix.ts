/**
 * Workaround for a known Windows WebView2 / Chromium TSF bug (Wails #6595,
 * WebView2Feedback #5675 / #5799) where CJK IME composition windows detach
 * from the input caret and appear in the top-left corner of the screen after
 * window activation (Alt+Tab / tray restore) or window resize.
 *
 * Performing a one-shot blur + focus on the active text input (preserving
 * cursor selection) forces WebView2 to re-sync caret bounds with Windows TSF.
 */

const NON_TEXT_INPUT_TYPES = new Set([
  'button',
  'checkbox',
  'color',
  'file',
  'hidden',
  'image',
  'radio',
  'range',
  'reset',
  'submit',
]);

function isTextEditable(el: Element | null): el is HTMLElement {
  if (!(el instanceof HTMLElement)) return false;
  if (el instanceof HTMLTextAreaElement) return !el.disabled && !el.readOnly;
  if (el instanceof HTMLInputElement) {
    return !el.disabled && !el.readOnly && !NON_TEXT_INPUT_TYPES.has(el.type);
  }
  return el.isContentEditable;
}

export function installWindowsImeFocusFix(): void {
  if (typeof window === 'undefined' || typeof navigator === 'undefined') return;
  if (!/Windows/i.test(navigator.userAgent)) return;

  let composing = false;
  let resyncing = false;
  let needsResync = false;
  let resizeTimer: number | undefined;

  const resyncElement = (el: HTMLElement) => {
    if (composing || resyncing) return;
    resyncing = true;
    needsResync = false;

    const selStart =
      el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement
        ? el.selectionStart
        : null;
    const selEnd =
      el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement
        ? el.selectionEnd
        : null;

    el.blur();
    window.requestAnimationFrame(() => {
      try {
        if (document.contains(el)) {
          el.focus({ preventScroll: true });
          if (
            selStart !== null &&
            selEnd !== null &&
            (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement)
          ) {
            try {
              el.setSelectionRange(selStart, selEnd);
            } catch {
              // Input types like email/number may not support setSelectionRange.
            }
          }
        }
      } finally {
        resyncing = false;
      }
    });
  };

  const scheduleResync = () => {
    const active = document.activeElement;
    if (isTextEditable(active)) {
      resyncElement(active);
    } else {
      needsResync = true;
    }
  };

  document.addEventListener('compositionstart', () => {
    composing = true;
  });
  document.addEventListener('compositionend', () => {
    composing = false;
  });

  window.addEventListener('focus', () => {
    window.requestAnimationFrame(scheduleResync);
  });

  window.addEventListener('resize', () => {
    if (resizeTimer !== undefined) {
      window.clearTimeout(resizeTimer);
    }
    resizeTimer = window.setTimeout(() => {
      resizeTimer = undefined;
      scheduleResync();
    }, 150);
  });

  document.addEventListener('focusin', (event) => {
    if (!needsResync || resyncing || composing) return;
    const target = event.target instanceof Element ? event.target : null;
    if (isTextEditable(target)) {
      resyncElement(target);
    }
  });
}
