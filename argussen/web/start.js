// Loaded before app.js: the device's stored settings, the language and the files that only some devices need.
// (document.write keeps the order: they are ready before app.js runs)
// ---------- storage ----------
function load(k, std) { try { const v = localStorage.getItem('argus.' + k); return v === null ? std : JSON.parse(v); } catch (e) { return std; } }

// ---------- language ----------
// The texts in the code are English and used as keys; the translations are in i18n-<language>.js (window.TRANSLATIONS) – only the
// chosen language is loaded.
// ArgusSen has one language (set by an administrator under Settings → General; "Automatic" there = Home Assistant's
// language). Each device can choose its own; "auto" on the device = ArgusSen's language (remembered as serverLanguage),
// or the phone's/browser's language before the server has answered.
const LANG_NAMES = { auto: 'Automatic', da: 'Dansk', en: 'English', de: 'Deutsch', fr: 'Français', sv: 'Svenska', nb: 'Norsk', nl: 'Nederlands' };
function langCode(v) {
  if (v && v !== 'auto' && LANG_NAMES[v]) return v;
  const sv = load('serverLanguage', '');
  if (sv && sv !== 'auto' && LANG_NAMES[sv]) return sv;
  const k = ((navigator.languages && navigator.languages[0]) || navigator.language || 'en').toLowerCase().slice(0, 2);
  if (k === 'no' || k === 'nn') return 'nb';
  return k !== 'au' && LANG_NAMES[k] ? k : 'en';
}
const LANG = langCode(load('language', 'auto'));
if (LANG !== 'en') document.write('<script src="i18n-' + LANG + '.js"><\/script>');
// The Android app opens the screens from file://: then its default server (standard.js, only in the Android build)
// is loaded too.
if (!/^https?:$/.test(location.protocol)) document.write('<script src="standard.js"><\/script>');
