export const APP_VERSION = process.env.NEXT_PUBLIC_APP_VERSION || 'v0.1.0';
export const APP_COMMIT = process.env.NEXT_PUBLIC_APP_COMMIT || 'dev';
export const APP_BUILD =
  process.env.NEXT_PUBLIC_APP_BUILD ||
  (APP_COMMIT && APP_COMMIT !== APP_VERSION ? `${APP_VERSION}+${APP_COMMIT}` : APP_VERSION);
