/** «Watch» screen: list of watch tasks. */
const watch = {
  title: 'Watch',
  subtitle: 'I will report when a task matches',
  empty:
    'No watch tasks yet. Create one in the Assistant: “notify me when you see plate 132”.',
  active: 'Enabled',
  paused: 'Disabled',
  enable: 'Enable',
  disable: 'Disable',
  delete: 'Delete',
  deleteTitle: 'Delete this task?',
  deleteBody: 'You will no longer get notifications for it.',
  cancel: 'Cancel',
  triggers: 'Matches: {{count}}',
  lastTriggered: 'Last: {{when}}',
  expires: 'Until {{when}}',
  once: 'Fires once',
  loadFailed: 'Could not load tasks',
  back: 'Back',
};

export default watch;
