const cameraSettings = {
  loading: 'Читаю настройки камеры…',
  unknownDevice: 'Сведения об устройстве недоступны',
  readOnly:
    'Этой камерой сервер не умеет управлять: настройки показаны только для чтения',
  tabCamera: 'Камера',
  tabAudio: 'Звук',

  videoSection: 'Видео',
  mainCodec: 'Кодек основного потока',
  mainSize: 'Разрешение',
  mainFps: 'Кадров в секунду',
  mainBitrate: 'Битрейт, кбит/с',
  bitrateHint: 'Больше — чётче картинка и больше места в архиве',
  subEnabled: 'Дополнительный поток',
  subSize: 'Разрешение доп. потока',
  subFps: 'Кадров в секунду (доп.)',

  imageSection: 'Изображение',
  mirror: 'Зеркало',
  flip: 'Переворот',

  nightSection: 'Ночной режим',
  colorToGray: 'Чёрно-белое ночью',
  irCut: 'ИК-фильтр',
  irCut_auto: 'Авто',
  irCut_on: 'Включён',
  irCut_off: 'Выключен',

  osdSection: 'Надпись на видео',
  osdEnabled: 'Показывать надпись',
  osdTemplate: 'Шаблон',
  osdTemplateHint:
    'Дата и время подставляются камерой: %d — день, %m — месяц, %Y — год, %H:%M:%S — время',
  osdSize: 'Размер',
  osdSizeSmall: 'Мелкий',
  osdSizeMedium: 'Обычный',
  osdSizeLarge: 'Крупный',

  audioSection: 'Микрофон камеры',
  hasMicrophone: 'Есть микрофон',
  micYes: 'Есть',
  micNo: 'Нет',
  audioEnabled: 'Звук включён',
  volume: 'Громкость по умолчанию',
  transcode: 'Перекодировать в AAC',
  detectionSection: 'Детекция звука',
  detectAudio: 'Искать звуковые события',
  audioThreshold: 'Порог уверенности',
  audioThresholdHint: 'От 0 до 1: ниже порога звук считается фоном',
  speakerSection: 'Динамик камеры',
  speakerEnabled: 'Разрешить передачу звука на камеру',
  speakerHint:
    'Без этой настройки кнопка «Говорить» в просмотре не появится: звук уйдёт в пустоту',
  audioUnavailable: 'Настройки звука этой камеры сервер не отдал',

  noChanges: 'Ничего не изменилось',
  badSize: 'Разрешение записывают как «1920x1080», а не «{{value}}»',
  saved: 'Настройки сохранены',
  saving: 'Сохраняю…',
  save: 'Сохранить',
  back: 'К камерам',
};

export default cameraSettings;
