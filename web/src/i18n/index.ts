import i18n from 'i18next';
import { initReactI18next } from 'react-i18next';
import ko from './locales/ko.json';
import en from './locales/en.json';

const savedLang = (() => {
  if (typeof window === 'undefined') return 'en';
  const stored = localStorage.getItem('air_lang');
  if (stored === 'ko' || stored === 'en') return stored;
  const browserLang = navigator.languages?.[0] || navigator.language || '';
  return browserLang.toLowerCase().startsWith('ko') ? 'ko' : 'en';
})();

i18n.use(initReactI18next).init({
  resources: {
    ko: { translation: ko },
    en: { translation: en },
  },
  lng: savedLang,
  fallbackLng: 'en',
  interpolation: {
    escapeValue: false,
  },
});

export default i18n;
