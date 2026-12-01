export function initCopy(root) {
  for (const button of root.querySelectorAll('[data-copy]')) {
    button.disabled = false;
    button.addEventListener('click', async () => {
      const block = button.closest('[data-command-block]');
      const code = block.querySelector('[data-copy-command]');
      const status = block.querySelector('[role="status"]');
      try {
        await navigator.clipboard.writeText(code.textContent);
        status.textContent = 'コピーしました';
      } catch {
        block.querySelector('details')?.setAttribute('open', '');
        const range = document.createRange();
        range.selectNodeContents(code);
        const selection = window.getSelection();
        selection.removeAllRanges();
        selection.addRange(range);
        status.textContent = 'コピーできませんでした。選択したコマンドを手動でコピーしてください。';
      }
    });
  }
}
