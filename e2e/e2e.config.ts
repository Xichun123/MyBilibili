import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import type { E2EConfig } from 'e2e';
import { desktop } from '@e2e-dev/desktop';
import { mobile } from '@e2e-dev/mobile';

const appVersion = JSON.parse(
  readFileSync(resolve(import.meta.dirname, '../mygo.json'), 'utf8'),
).version as string;

export default {
  tests: 'tests/**/*.e2e.ts',
  workers: 1,
  targets: [
    {
      name: 'mac',
      engine: desktop(),
      app: {
        appPath: '../build/darwin-arm64/MyBilibili.app',
      },
    },
    {
      name: 'android',
      engine: mobile({
        platform: 'android',
        device: process.env.ANDROID_DEVICE,
        videoTouches: false,
      }),
      app: {
        bundleId: 'com.mybilibili',
        appPath: `../build/android/mybilibili-${appVersion}.apk`,
      },
    },
  ],
} satisfies E2EConfig;
