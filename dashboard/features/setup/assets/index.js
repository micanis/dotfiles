import { initCopy } from 'shared/copy.js';

export function initSetup() {
  for (const section of document.querySelectorAll('[data-setup]')) initCopy(section);
}
