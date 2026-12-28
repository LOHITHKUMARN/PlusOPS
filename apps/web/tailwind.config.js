/** @type {import('tailwindcss').Config} */
export default {
  darkMode: 'class',
  content: ['./index.html', './src/**/*.{js,ts,jsx,tsx}'],
  theme: {
    extend: {
      colors: {
        pulse: {
          bg: '#060913',
          surface: '#0d1322',
          border: '#1c263b',
          accent: '#06b6d4',
        },
      },
    },
  },
  plugins: [],
};
