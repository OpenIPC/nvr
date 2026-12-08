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
  history: 'History',
  historyTitle: 'Trigger history',
  historyEmpty: 'This task has not triggered yet.',
  historyEmptyLegacy:
    'The log has been kept since 8 December. The task triggered {{count}} times before that, but those cases were not saved.',
  suppressed: 'suppressed matches: {{count}}',
  back: 'Back',
};

export default watch;
