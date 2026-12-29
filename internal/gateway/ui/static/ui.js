// Theme switch and chart readout. Everything else works without scripts.
(function () {
  const root = document.documentElement;
  try {
    const m = localStorage.getItem('gv-mode');
    if (m === 'light' || m === 'dark') root.dataset.mode = m;
  } catch (e) {}

  document.addEventListener('click', (e) => {
    if (!e.target.closest('[data-theme-toggle]')) return;
    const now = root.dataset.mode || (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light');
    root.dataset.mode = now === 'dark' ? 'light' : 'dark';
    try { localStorage.setItem('gv-mode', root.dataset.mode); } catch (err) {}
  });

  document.addEventListener('DOMContentLoaded', () => {
    for (const chart of document.querySelectorAll('[data-chart]')) {
      const values = JSON.parse(chart.dataset.chart);
      const plot = chart.querySelector('.chart-plot');
      const cursor = chart.querySelector('.chart-cursor');
      const readout = chart.parentElement.querySelector('[data-readout]');
      const summary = readout.textContent;
      plot.addEventListener('pointermove', (e) => {
        const box = plot.getBoundingClientRect();
        const share = Math.min(1, Math.max(0, (e.clientX - box.left) / box.width));
        const value = values[Math.round(share * (values.length - 1))];
        cursor.hidden = false;
        cursor.style.left = share * 100 + '%';
        readout.textContent = value || 'no data';
      });
      plot.addEventListener('pointerleave', () => {
        cursor.hidden = true;
        readout.textContent = summary;
      });
    }
  });
})();
