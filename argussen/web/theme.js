// Sets the theme before the first paint (app.js loads at the end of <body>); app.js sets it again when it changes.
try {
  if ((JSON.parse(localStorage.getItem('argus.opt')) || {}).theme === 'round') document.documentElement.dataset.tone = 'round';
} catch (e) {}
