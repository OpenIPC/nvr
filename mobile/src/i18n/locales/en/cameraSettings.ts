const cameraSettings = {
  loading: 'Reading the camera settings…',
  unknownDevice: 'Device details are unavailable',
  readOnly:
    'The server cannot manage this camera: the settings are shown read-only',
  tabCamera: 'Camera',
  tabAudio: 'Audio',

  videoSection: 'Video',
  mainCodec: 'Main stream codec',
  mainSize: 'Resolution',
  mainFps: 'Frames per second',
  mainBitrate: 'Bitrate, kbit/s',
  bitrateHint: 'Higher means a sharper picture and more archive space',
  subEnabled: 'Sub stream',
  subSize: 'Sub stream resolution',
  subFps: 'Frames per second (sub)',

  imageSection: 'Image',
  mirror: 'Mirror',
  flip: 'Flip',

  nightSection: 'Night mode',
  colorToGray: 'Black and white at night',
  irCut: 'IR filter',
  irCut_auto: 'Auto',
  irCut_on: 'On',
  irCut_off: 'Off',

  osdSection: 'Video caption',
  osdEnabled: 'Show the caption',
  osdTemplate: 'Template',
  osdTemplateHint:
    'The camera substitutes date and time: %d day, %m month, %Y year, %H:%M:%S time',
  osdSize: 'Size',
  osdSizeSmall: 'Small',
  osdSizeMedium: 'Normal',
  osdSizeLarge: 'Large',

  audioSection: 'Camera microphone',
  hasMicrophone: 'Has a microphone',
  micYes: 'Yes',
  micNo: 'No',
  audioEnabled: 'Audio enabled',
  volume: 'Default volume',
  transcode: 'Transcode to AAC',
  detectionSection: 'Sound detection',
  detectAudio: 'Detect sound events',
  audioThreshold: 'Confidence threshold',
  audioThresholdHint: 'From 0 to 1: below the threshold a sound is treated as background',
  speakerSection: 'Camera speaker',
  speakerEnabled: 'Allow sending audio to the camera',
  speakerHint:
    'Without this setting the “Talk” button does not appear in the player: the sound would go nowhere',
  audioUnavailable: 'The server did not return the audio settings of this camera',

  noChanges: 'Nothing has changed',
  badSize: 'Resolution is written as “1920x1080”, not “{{value}}”',
  saved: 'Settings saved',
  saving: 'Saving…',
  save: 'Save',
  back: 'To cameras',
};

export default cameraSettings;
