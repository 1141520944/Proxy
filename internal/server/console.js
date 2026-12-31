const rows = [...document.querySelectorAll('.row')];
const refresh = document.querySelector('#refresh');
const platform = navigator.platform || '';
const preferred = platform.startsWith('Win') ? 'windows-amd64' : platform.startsWith('Mac') ? 'darwin-arm64' : 'linux-amd64';
for (const select of document.querySelectorAll('select')) {
  if (select.querySelector(`[value="${preferred}"]`)) select.value = preferred;
}
for (const form of document.querySelectorAll('.actions')) {
  form.addEventListener('submit', event => {
    if (event.submitter?.value === 'delete' && !confirm(`删除端口 ${form.elements.port.value} 的映射？现有连接将断开，旧客户端凭据将失效。`)) event.preventDefault();
  });
}
async function update() {
  try {
    const response = await fetch('/api/tunnels');
    if (!response.ok) throw new Error();
    const data = await response.json();
    if (rows.length !== data.length || rows.some((row, i) =>
      +row.dataset.port !== data[i].Port || row.dataset.paused !== String(data[i].Paused) ||
      row.querySelector('.name').textContent !== data[i].Name || +row.querySelector('.local').textContent !== data[i].LocalPort)) {
      refresh.textContent = '映射已变更，请刷新页面';
      return;
    }
    data.forEach((item, i) => {
      const badge = rows[i].querySelector('.badge');
      badge.className = 'badge' + (item.Online ? ' online' : item.Error ? ' offline' : '');
      badge.textContent = item.Online ? '在线' : item.Paused ? '已暂停' : item.Error || '待连接';
      rows[i].querySelector('.active').textContent = item.Active;
    });
    document.querySelector('#summary').textContent = `${data.filter(row => row.Online).length} / ${data.length}`;
    document.querySelector('#unit').textContent = '在线';
    refresh.textContent = '每 3 秒刷新状态';
  } catch {
    refresh.textContent = '后台连接中断，正在重试…';
  } finally {
    setTimeout(update, 3000);
  }
}
update();
