import { defineConfig } from '@playwright/test';
import fs from 'node:fs';

function detectChrome(): string | undefined {
  if (process.env.AGENTEYE_CHROME_BIN) return process.env.AGENTEYE_CHROME_BIN;
  if (process.platform === 'win32') {
    const winChrome = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
    if (fs.existsSync(winChrome)) return winChrome;
  }
  return undefined;
}

const executablePath = detectChrome();

export default defineConfig({
  testDir: './tests',
  timeout: 6000,
  use: {
    headless: true,
    ...(executablePath ? { launchOptions: { executablePath } } : {}),
  },
});
