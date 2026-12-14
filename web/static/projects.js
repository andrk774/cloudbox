// Mango admin switcher. Keep a local copy in each service so login never depends on another host.
(() => {
  'use strict';
  const base = 'https://id.mangoecosystem.ru/admin/mango-ecosystem/console/mango';
  const projects = [
    ['id', 'Mango ID', 'Экосистема и доступ', base + '/', 'M12 2 3 6v6q1 6 9 10 8-4 9-10V6ZM8 12l3 3 5-6'],
    ['social', 'SocialNet', 'Люди и контент', 'https://social.mangoecosystem.ru/admin', 'M14 8a4 4 0 1 1-8 0 4 4 0 1 1 8 0M2 21a8 7 0 0 1 16 0M18 5q5 3 0 6m1 3q3 1 3 5'],
    ['messenger', 'Messenger', 'Чаты и звонки', 'https://messenger.mangoecosystem.ru/admin/', 'M21 11a9 9 0 0 1-13 8L3 21l1-6A9 9 0 1 1 21 11ZM8 10h8m-8 4h5'],
    ['cloud', 'CloudBox', 'Файлы и хранилище', 'https://cloud.mangoecosystem.ru/#/admin', 'M6 19a5 5 0 0 1-1-10 7 7 0 0 1 14 1 4.5 4.5 0 0 1 0 9Z'],
    ['store', 'Mango Store', 'Приложения и обновления', base + '/admin/apps', 'M4 8h16l1 13H3ZM9 10V6a3 3 0 1 1 6 0v4'],
    ['mail', 'Mango Mail', 'Почта и команды', 'https://mangoecosystem.ru/work/admin/mail', 'M3 5h18v14H3zM3 6l9 7 9-7'],
    ['ai', 'Mango AI', 'Модель и лимиты', 'https://mangoecosystem.ru/work/admin/ai', 'm10 3 2.5 7L20 13l-7.5 2.5L10 22l-2.5-6.5L1 13l6.5-3ZM19 2v6m-3-3h6'],
    ['lab', 'Mango Lab', 'Устройства и тесты', base + '/lab', 'M7 2h10q2 0 2 2v16q0 2-2 2H7q-2 0-2-2V4q0-2 2-2ZM10 18h4']
  ];
  const hosts = new Set(projects.map(p => new URL(p[3]).origin));
  const icon = path => '<svg width="21" height="21" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="' + path + '"/></svg>';
  const grid = icon('M3 3h7v7H3zm11 0h7v7h-7zM3 14h7v7H3zm11 0h7v7h-7z');
  const tile = p => '<span class="mp-tile" data-mp="' + p[0] + '">' + icon(p[4]) + '</span>';
  const key = 'mango.admin.theme.v2';
  const system = matchMedia('(prefers-color-scheme: dark)');
  function initialTheme() {
    let value;
    try { value = localStorage.getItem(key); } catch {}
    return ['light', 'dark'].includes(value) ? value : system.matches ? 'dark' : 'light';
  }
  class MangoProjects extends HTMLElement {
    connectedCallback() {
      if (this.firstChild) return;
      const active = projects.find(p => p[0] === this.getAttribute('current'));
      if (!active) return;
      const compact = this.hasAttribute('compact');
      const integrated = hosts.has(location.origin) && !navigator.userAgent.includes('MangoNativeAdmin/1');
      this.innerHTML = (compact ? '' : '<div class="mp-brand">' + tile(active) + '<div><strong>' + active[1] + '</strong><small>' + active[2] + '</small></div></div>') +
        (integrated ? '<button class="mp-open" type="button" aria-label="Проекты" aria-haspopup="dialog">' + grid + '<span>Проекты</span></button>' : '') +
        (compact ? '' : '<button class="mp-mode" type="button"></button>');
      if (!compact) {
        const button = this.querySelector('.mp-mode');
        const apply = theme => {
          this.dataset.mode = theme;
          button.title = theme === 'dark' ? 'Светлая тема' : 'Тёмная тема';
          button.setAttribute('aria-label', button.title);
          button.innerHTML = icon(theme === 'dark' ? 'M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.5 1.5m11 11L19 19M5 19l1.5-1.5m11-11L19 5M17 12a5 5 0 1 1-10 0 5 5 0 1 1 10 0' : 'M20.5 14.2A9 9 0 1 1 9.8 3.5 9 9 0 0 0 20.5 14.2Z');
        };
        apply(initialTheme());
        button.onclick = () => {
          apply(this.dataset.mode === 'dark' ? 'light' : 'dark');
          try { localStorage.setItem(key, this.dataset.mode); } catch {}
        };
      }
      if (!integrated) return;
      this.querySelector('.mp-open').onclick = () => {
        const dialog = document.createElement('dialog');
        dialog.className = 'mp-dialog';
        dialog.setAttribute('aria-label', 'Проекты Mango');
        dialog.innerHTML = '<div class="mp-title"><strong>Проекты Mango</strong><button type="button" aria-label="Закрыть">' + icon('M6 6l12 12M6 18 18 6') + '</button></div>' +
          '<input type="search" aria-label="Поиск проекта" placeholder="Найти проект или раздел" autocomplete="off">' +
          '<div class="mp-list">' + projects.map(p =>
            '<a href="' + p[3] + '" referrerpolicy="no-referrer"' + (p === active ? ' aria-current="page"' : '') + '>' +
            tile(p) + '<div><strong>' + p[1] + '</strong><small>' + p[2] + '</small></div>' +
            (p === active ? icon('m5 12 5 5 9-10') : '') + '</a>').join('') +
          '</div><p role="status" hidden>Проектов не найдено</p><small>Каждый сервис проверяет ваши права при переходе.</small>';
        this.append(dialog);
        const search = dialog.querySelector('input');
        search.oninput = () => {
          const q = search.value.trim().toLowerCase();
          for (const a of dialog.querySelectorAll('a')) a.hidden = !a.textContent.toLowerCase().includes(q);
          dialog.querySelector('p').hidden = !!dialog.querySelector('a:not([hidden])');
        };
        dialog.querySelector('button').onclick = () => dialog.close();
        dialog.querySelector('[aria-current]').onclick = e => { e.preventDefault(); dialog.close(); };
        dialog.addEventListener('click', event => {
          if (event.target !== dialog) return;
          const box = dialog.getBoundingClientRect();
          if (event.clientX < box.left || event.clientX > box.right || event.clientY < box.top || event.clientY > box.bottom) dialog.close();
        });
        dialog.onclose = () => dialog.remove();
        dialog.showModal();
      };
    }
  }
  if (!customElements.get('mango-projects')) customElements.define('mango-projects', MangoProjects);
})();
