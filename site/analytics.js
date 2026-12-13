// Google Analytics 4 for tokendot.app. The privacy page says what it collects.
// It runs on tokendot.app only, so local previews and Pages preview URLs send nothing,
// and it is a file of its own because the Content-Security-Policy allows no inline scripts.
(() => {
  'use strict';

  if (location.hostname !== 'tokendot.app') return;
  const id = 'G-Z8RD47N3V9';
  window.dataLayer = window.dataLayer || [];
  window.gtag = function gtag() {
    window.dataLayer.push(arguments);
  };
  window.gtag('js', new Date());
  window.gtag('config', id);

  const tag = document.createElement('script');
  tag.async = true;
  tag.src = 'https://www.googletagmanager.com/gtag/js?id=' + id;
  document.head.appendChild(tag);
})();
