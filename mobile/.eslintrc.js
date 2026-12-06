module.exports = {
  root: true,
  extends: '@react-native',
  overrides: [
    {
      // Тестовые файлы и настройка jest живут по правилам jest: глобальные
      // `jest`, `describe`, `it` объявлены средой, иначе линт ругался бы на
      // каждый тест «'jest' is not defined».
      files: ['jest.setup.js', '__tests__/**/*'],
      env: { jest: true },
    },
  ],
};
