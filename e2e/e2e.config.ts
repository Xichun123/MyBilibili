import type { E2EConfig } from 'e2e';
import { desktop } from '@e2e-dev/desktop';

export default {
  tests: 'tests/**/*.e2e.ts',
  targets: [
    {
      name: 'mac',
      engine: desktop(),
      app: {
        appPath: '../build/darwin-arm64/MyBilibili.app',
      },
    },
  ],
} satisfies E2EConfig;
