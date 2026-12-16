// TokenDot website. The page works without this file; it only
// 1. points the download buttons at the visitor's system and moves that
//    system's download card first,
// 2. adds sample tokens to the hero's tray panel every few seconds,
// 3. closes the header's menus (language, and the WeChat QR code on the Simplified Chinese
//    pages) on a click outside them or on Escape,
// 4. plays the silent tour while it is on screen, and
// 5. plays the film in a dialog instead of opening the file, and
// 6. shows the copy button next to the Homebrew command.
(() => {
  'use strict';

  function detectSystem() {
    const ua = navigator.userAgent || '';
    const platform = (navigator.userAgentData && navigator.userAgentData.platform) || navigator.platform || '';
    // Phones and tablets get the default button: there is nothing to install on them.
    if (/Android|iPhone|iPad|iPod|Mobile/i.test(ua)) return null;
    if (/Mac/i.test(platform) || /Macintosh/.test(ua)) return navigator.maxTouchPoints > 1 ? null : 'mac';
    if (/Win/i.test(platform) || /Windows/.test(ua)) return 'win';
    if (/CrOS/.test(ua)) return null;
    if (/Linux/i.test(platform) || /Linux|X11/.test(ua)) return 'linux';
    return null;
  }

  function adaptDownloads() {
    const sys = detectSystem();
    if (!sys) return;
    // The download links live once, in the install section; the buttons borrow them.
    // Windows gets the x64 installer, which Windows 11 on ARM runs too. Linux keeps pointing at the
    // download cards: the browser does not say which CPU to pick, and the AppImage needs a step first.
    const file = { mac: 'dmg', win: 'exe' }[sys];
    const link = file && document.querySelector('[data-file="' + file + '"]');
    const key = 'label' + sys.charAt(0).toUpperCase() + sys.slice(1);
    for (const a of document.querySelectorAll('[data-download]')) {
      if (a.dataset[key]) a.textContent = a.dataset[key];
      if (link) a.href = link.href;
    }
    const col = document.querySelector('.os-card[data-os="' + sys + '"]');
    if (col) {
      col.classList.add('current');
      col.parentNode.prepend(col);
    }
  }

  function fmtTok(v) {
    if (v >= 1e9) return (v / 1e9).toFixed(2) + 'B';
    if (v >= 1e6) return (v / 1e6).toFixed(1) + 'M';
    if (v >= 1e3) return (v / 1e3).toFixed(1) + 'K';
    return String(Math.round(v));
  }

  const usd2 = new Intl.NumberFormat('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  const usd0 = new Intl.NumberFormat('en-US', { maximumFractionDigits: 0 });
  function fmtUSD(v) {
    return '$' + (v >= 1000 ? usd0.format(v) : usd2.format(v));
  }

  // Every 1.5 to 3 seconds one model gets 20K to 80K more tokens, picked by its share of
  // today's tokens, and the total cost grows at that model's sample price (the rows show
  // tokens only, as in the app). Stops while the tab is hidden, the panel is off screen or
  // the visitor asks for less motion.
  function tickTray() {
    const tray = document.querySelector('.tray');
    if (!tray || !('IntersectionObserver' in window)) return;
    const segs = tray.querySelectorAll('.pop-strip i');
    const rows = [...tray.querySelectorAll('.pop-model[data-tokens]')].map((el, i) => {
      const tokens = Number(el.dataset.tokens);
      const cost = el.dataset.cost == null ? null : Number(el.dataset.cost);
      return { tokens, cost, price: cost == null ? 0 : cost / tokens, tokEl: el.querySelector('.r'), seg: segs[i] };
    });
    const totalTok = tray.querySelector('[data-total-tokens]');
    const totalCost = tray.querySelector('[data-total-cost]');
    const barTok = tray.querySelector('[data-bar-tokens]');
    if (!rows.length || !totalTok || !totalCost) return;
    const reduce = window.matchMedia('(prefers-reduced-motion: reduce)');
    let onScreen = false;
    let timer = 0;

    const schedule = () => {
      clearTimeout(timer);
      timer = 0;
      if (onScreen && !document.hidden && !reduce.matches) timer = setTimeout(step, 1500 + Math.random() * 1500);
    };
    const step = () => {
      const sum = rows.reduce((a, r) => a + r.tokens, 0);
      let pick = Math.random() * sum;
      const row = rows.find(r => (pick -= r.tokens) < 0) || rows[0];
      const add = 20000 + Math.random() * 60000;
      row.tokens += add;
      if (row.cost != null) row.cost += add * row.price;
      render();
      schedule();
    };
    const render = () => {
      let tokens = 0;
      let cost = 0;
      for (const r of rows) {
        tokens += r.tokens;
        r.tokEl.textContent = fmtTok(r.tokens);
        if (r.cost != null) cost += r.cost;
        if (r.seg) r.seg.style.flexGrow = String(r.tokens / 1e6);
      }
      totalTok.textContent = fmtTok(tokens);
      totalCost.textContent = fmtUSD(cost);
      if (barTok) barTok.textContent = fmtTok(tokens);
    };

    new IntersectionObserver(entries => {
      onScreen = entries[entries.length - 1].isIntersecting;
      schedule();
    }).observe(tray);
    document.addEventListener('visibilitychange', schedule);
    if (reduce.addEventListener) reduce.addEventListener('change', schedule);
  }

  function closeMenus() {
    const menus = document.querySelectorAll('.site-head details');
    if (!menus.length) return;
    document.addEventListener('click', e => {
      for (const menu of menus) if (menu.open && !menu.contains(e.target)) menu.open = false;
    });
    document.addEventListener('keydown', e => {
      if (e.key !== 'Escape') return;
      for (const menu of menus) {
        if (!menu.open) continue;
        menu.open = false;
        menu.querySelector('summary').focus();
      }
    });
  }

  // The tour has no sound, so it plays on its own once it is mostly on screen and pauses when it
  // leaves. It stays still when the visitor asks for less motion or to save data, and once they pause
  // it themselves; the controls are always there.
  function playTour() {
    const video = document.querySelector('.tour video');
    if (!video || !('IntersectionObserver' in window)) return;
    if (navigator.connection && navigator.connection.saveData) return;
    const reduce = window.matchMedia('(prefers-reduced-motion: reduce)');
    let onScreen = false;
    let held = false;
    let ours = false;

    const update = () => {
      if (onScreen && !held && !reduce.matches) {
        if (video.paused) video.play().catch(() => {});
      } else if (!video.paused) {
        ours = true;
        video.pause();
      }
    };
    video.addEventListener('pause', () => {
      if (!ours) held = true;
      ours = false;
    });
    video.addEventListener('play', () => { held = false; });
    new IntersectionObserver(entries => {
      onScreen = entries[entries.length - 1].isIntersecting;
      update();
    }, { threshold: 0.5 }).observe(video);
    if (reduce.addEventListener) reduce.addEventListener('change', update);
  }

  // The film has sound, so it only plays after a click, in a dialog with its own controls. The poster
  // and the file load on the first open. A link to #film, as in the READMEs, opens the dialog on load;
  // the browser may then wait for a click on play.
  function filmDialog() {
    const link = document.querySelector('[data-film]');
    const dialog = document.querySelector('dialog.film');
    if (!link || !dialog || typeof dialog.showModal !== 'function') return;
    const video = dialog.querySelector('video');
    const open = () => {
      if (!video.poster && video.dataset.poster) video.poster = video.dataset.poster;
      if (!dialog.open) dialog.showModal();
      video.play().catch(() => {});
    };
    link.addEventListener('click', e => {
      e.preventDefault();
      open();
    });
    dialog.querySelector('.film-close').addEventListener('click', () => dialog.close());
    // The dialog has no padding, so a click on the element itself is a click on the backdrop.
    dialog.addEventListener('click', e => {
      if (e.target === dialog) dialog.close();
    });
    dialog.addEventListener('close', () => {
      video.pause();
      if (location.hash === '#film') history.replaceState(null, '', location.pathname + location.search);
    });
    if (location.hash === '#film') open();
  }

  // The clipboard is only there on https and localhost. If writing fails, the command is selected
  // instead, so the visitor is one keystroke from copying it.
  function copyCommands() {
    if (!navigator.clipboard || !window.isSecureContext) return;
    for (const btn of document.querySelectorAll('.cmd-copy')) {
      const box = btn.closest('.cmd');
      const code = box.querySelector('code');
      const status = box.querySelector('[role="status"]');
      let timer;
      btn.hidden = false;
      btn.addEventListener('click', () => {
        navigator.clipboard.writeText(code.textContent).then(() => {
          btn.classList.add('done');
          status.textContent = btn.dataset.copied;
          clearTimeout(timer);
          timer = setTimeout(() => {
            btn.classList.remove('done');
            status.textContent = '';
          }, 1600);
        }, () => getSelection().selectAllChildren(code));
      });
    }
  }

  adaptDownloads();
  tickTray();
  closeMenus();
  playTour();
  filmDialog();
  copyCommands();
})();
