export function readContext() {
  return JSON.parse(document.querySelector('#inventory').textContent);
}
