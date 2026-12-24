/** g9 shard: public components batch one (confirm / cron / errorBoundary / impersonation / notificationBell / onboarding). */
export const en: Record<string, string> = {
  // ui.confirm.* -- ConfirmDialogBody default buttons (confirmText/cancelText props take precedence)
  'ui.confirm.confirm': 'Confirm',
  'ui.confirm.cancel': 'Cancel',

  // ui.cron.* -- CronInput labels/hints/preview + describeCron human-readable tiers
  'ui.cron.expressionLabel': 'Cron expression',
  'ui.cron.fieldsHint': 'Five fields: minute hour day month weekday',
  'ui.cron.timezoneLabel': 'Timezone',
  'ui.cron.previewing': 'Loading preview…',
  'ui.cron.previewNext': 'Preview next {count} runs',
  'ui.cron.previewError': 'Preview failed. Check the expression and try again.',
  'ui.cron.everyMinute': 'Every minute',
  'ui.cron.hourlyAt': 'Every hour (at minute {minute})',
  'ui.cron.dailyAt': 'Every day at {time}',
  'ui.cron.weeklyAt': 'Every {day} at {time}',
  'ui.cron.dow.0': 'Sunday',
  'ui.cron.dow.1': 'Monday',
  'ui.cron.dow.2': 'Tuesday',
  'ui.cron.dow.3': 'Wednesday',
  'ui.cron.dow.4': 'Thursday',
  'ui.cron.dow.5': 'Friday',
  'ui.cron.dow.6': 'Saturday',
  'ui.cron.dow.7': 'Sunday',

  // ui.errorBoundary.* -- ErrorBoundary default error state (class component, module-level t)
  'ui.errorBoundary.title': 'Something went wrong',
  'ui.errorBoundary.retry': 'Retry',

  // ui.impersonation.* -- ImpersonationBanner default banner (label prop takes precedence)
  'ui.impersonation.banner': 'You are in an admin impersonation session',

  // ui.notificationBell.* -- NotificationBell panel
  'ui.notificationBell.notifications': 'Notifications',
  'ui.notificationBell.listAria': 'Notification list',
  'ui.notificationBell.markAllRead': 'Mark all as read',
  'ui.notificationBell.loading': 'Loading…',
  'ui.notificationBell.empty': 'No notifications',
  'ui.notificationBell.loadFailed': 'Failed to load notifications',
  'ui.notificationBell.retry': 'Retry',
  'ui.notificationBell.viewAll': 'View all notifications',

  // ui.onboarding.* -- OnboardingChecklist default title/progress/aria (title prop takes precedence)
  'ui.onboarding.defaultTitle': 'Getting started',
  'ui.onboarding.createWorkspace': 'Create your first workspace',
  'ui.onboarding.allDone': 'All done. Enjoy the ride!',
  'ui.onboarding.progressCount': '{done}/{total} completed',
  'ui.onboarding.dismissAria': 'Dismiss getting started checklist',
  'ui.onboarding.complete': 'Complete',
  'ui.onboarding.progress': 'Progress',
}

export const zh: Record<string, string> = {
  'ui.confirm.confirm': '确认',
  'ui.confirm.cancel': '取消',

  'ui.cron.expressionLabel': 'Cron 表达式',
  'ui.cron.fieldsHint': '五字段：分 时 日 月 周',
  'ui.cron.timezoneLabel': '时区',
  'ui.cron.previewing': '预览中…',
  'ui.cron.previewNext': '预览下次 {count} 次',
  'ui.cron.previewError': '预览失败，请检查表达式后重试',
  'ui.cron.everyMinute': '每分钟',
  'ui.cron.hourlyAt': '每小时（第 {minute} 分）',
  'ui.cron.dailyAt': '每天 {time}',
  'ui.cron.weeklyAt': '每{day} {time}',
  'ui.cron.dow.0': '周日',
  'ui.cron.dow.1': '周一',
  'ui.cron.dow.2': '周二',
  'ui.cron.dow.3': '周三',
  'ui.cron.dow.4': '周四',
  'ui.cron.dow.5': '周五',
  'ui.cron.dow.6': '周六',
  'ui.cron.dow.7': '周日',

  'ui.errorBoundary.title': '出错了',
  'ui.errorBoundary.retry': '重试',

  'ui.impersonation.banner': '您正处于管理员模拟会话',

  'ui.notificationBell.notifications': '通知',
  'ui.notificationBell.listAria': '通知列表',
  'ui.notificationBell.markAllRead': '全部已读',
  'ui.notificationBell.loading': '加载中…',
  'ui.notificationBell.empty': '暂无通知',
  'ui.notificationBell.loadFailed': '加载通知失败',
  'ui.notificationBell.retry': '重试',
  'ui.notificationBell.viewAll': '查看全部通知',

  'ui.onboarding.defaultTitle': '开始使用',
  'ui.onboarding.createWorkspace': '创建第一个工作区',
  'ui.onboarding.allDone': '全部完成，开始你的旅程吧！',
  'ui.onboarding.progressCount': '已完成 {done}/{total} 项',
  'ui.onboarding.dismissAria': '关闭引导清单',
  'ui.onboarding.complete': '完成',
  'ui.onboarding.progress': '进度',
}
