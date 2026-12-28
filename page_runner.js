// Embedded only in Neon's local preview wrapper. A fixed set of DOM actions
// runs inside a disposable browser profile. No page text leaves the frame.
function runLocalChecks(steps, resultPath) {
  'use strict';
  const frame = document.querySelector('iframe');
  const pause = (ms) => new Promise(resolve => setTimeout(resolve, ms));
  let completed = 0;
  const report = (code) => {
    // Only a code and counter are sent back to the local capture process.
    const request = new XMLHttpRequest();
    request.open('POST', resultPath, false);
    request.send(JSON.stringify({ completed, code }));
  };
  const visible = (el) => {
    if (!el || !el.isConnected || !el.getClientRects().length) return false;
    const rect = el.getBoundingClientRect();
    if (!rect.width || !rect.height) return false;
    for (let node = el; node; node = node.parentElement) {
      const css = node.ownerDocument.defaultView.getComputedStyle(node);
      if (['hidden', 'collapse'].includes(css.visibility) || css.display === 'none' || Number(css.opacity) === 0) return false;
    }
    return true;
  };
  // innerText includes fully transparent descendants. Check the rendered
  // ranges too, or a hidden success label can turn a failing test green.
  const drawnText = (el, firstOnly = false) => {
    const doc = el.ownerDocument;
    const walker = doc.createTreeWalker(el, 4); // SHOW_TEXT
    const range = doc.createRange();
    const chunks = [];
    let node;
    while ((node = walker.nextNode())) {
      if (!node.nodeValue.trim() || !visible(node.parentElement)) continue;
      range.selectNodeContents(node);
      if (![...range.getClientRects()].some((r) => r.width > 0 && r.height > 0)) continue;
      if (firstOnly) return true;
      chunks.push(node.nodeValue);
    }
    return firstOnly ? false : chunks;
  };
  const hasContent = (doc) => drawnText(doc.body, true) ||
    [...doc.querySelectorAll('img,svg,canvas,video,button,input,textarea,select')]
      .some((el) => visible(el) && (el.localName !== 'img' || el.naturalWidth > 0));
  const protectedInput = (el) => el.matches('input[type=password i], input[type=file i], input[type=hidden i]') ||
    /password|one-time-code|cc-|username/i.test(el.getAttribute('autocomplete') || '');
  const notifyInput = (el) => {
    for (const type of ['input', 'change']) {
      el.dispatchEvent(new el.ownerDocument.defaultView.Event(type, { bubbles: true }));
    }
  };
  const check = (doc, step) => {
    let matches;
    try { matches = doc.querySelectorAll(step.selector); }
    catch { return 'selector'; }
    if (matches.length > 1) return 'many';
    const el = matches[0];
    if (step.action === 'hidden') return visible(el) ? 'shown' : '';
    if (!visible(el)) return 'missing';
    if (step.action === 'visible') return '';
    if (protectedInput(el)) return 'protected';
    if (step.action === 'text') {
      const pieces = drawnText(el);
      const expected = step.value.replace(/\s+/g, ' ');
      return ['', ' '].some((gap) => pieces.join(gap).replace(/\s+/g, ' ').includes(expected)) ? '' : 'wrong_text';
    }
    if (step.action === 'value') return el.value === step.value ? '' : 'wrong_value';
    if (step.action === 'focused') return doc.activeElement === el ? '' : 'wrong_focus';
    const disabled = !!el.closest(':disabled, [aria-disabled="true" i], [inert]');
    if (step.action === 'enabled' || step.action === 'disabled') {
      if (!el.matches('button, input, textarea, select, [role], [aria-disabled]')) return 'protected';
      return disabled === (step.action === 'disabled') ? '' : 'wrong_state';
    }
    const toggle = ['check', 'uncheck'].includes(step.action);
    const checked = ['check', 'checked'].includes(step.action);
    if (toggle || ['checked', 'unchecked'].includes(step.action)) {
      if (!el.matches('input[type=checkbox i]')) return 'protected';
      if (!el.indeterminate && el.checked === checked) return '';
      if (!toggle) return 'wrong_check';
    }
    if (disabled) return 'readonly';
    el.scrollIntoView({ block: 'center', inline: 'nearest', behavior: 'instant' });
    const rect = el.getBoundingClientRect();
    const hit = doc.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2);
    if (!hit || !el.contains(hit)) return 'blocked';
    if (step.action === 'focus') {
      el.focus();
      return doc.activeElement === el ? '' : 'wrong_focus';
    }
    if (toggle) {
      el.click();
      return !el.indeterminate && el.checked === checked ? '' : 'wrong_check';
    }
    if (step.action === 'click') {
      if (el.closest('a[href]:not([href^="#"]), [download], [formaction]') ||
          (el.closest('label')?.control && protectedInput(el.closest('label').control))) return 'protected';
      if (typeof el.click !== 'function') return 'blocked';
      el.click();
      return '';
    }
    if (step.action === 'fill') {
      if (!el.matches('textarea, input') || !['text', 'search', 'number', 'textarea'].includes(el.type)) return 'protected';
      if (el.readOnly) return 'readonly';
    } else if (step.action === 'select') {
      if (!el.matches('select') || el.multiple) return 'protected';
      if (![...el.options].some(o => o.value === step.value && !o.matches(':disabled'))) return 'option';
    } else return 'protected';
    // Use the native setter so a framework's input listener sees the change.
    const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), 'value')?.set;
    if (!setter) return 'readonly';
    setter.call(el, step.value);
    notifyInput(el);
    return el.value === step.value ? '' : 'wrong_value';
  };
  window.addEventListener('load', async () => {
    try {
      await pause(100);
      for (const step of steps) {
        let error;
        for (let attempt = 0; attempt <= 24; attempt++) {
          error = check(frame.contentDocument, step);
          if (!error || ['protected', 'selector', 'many'].includes(error)) break;
          // Never replay a click or write after it changed the page.
          if (error === 'wrong_value' && step.action !== 'value') break;
          if (error === 'wrong_check' && ['check', 'uncheck'].includes(step.action)) break;
          if (error === 'wrong_focus' && step.action === 'focus') break;
          await pause(40);
        }
        if (error) return report(error);
        completed++;
        await pause(25);
      }
      await pause(125);
      // Let asynchronous first paint settle. Do not replay any actions.
      for (let i = 0; i <= 20; i++) {
        const doc = frame.contentDocument;
        if (!doc?.body) return report('navigation');
        if (hasContent(doc)) {
          if (doc.documentElement.scrollWidth > doc.documentElement.clientWidth + 1) return report('overflow');
          return report('ok');
        }
        await pause(50);
      }
      report('blank');
    } catch {
      report('navigation');
    }
  }, { once: true });
}
