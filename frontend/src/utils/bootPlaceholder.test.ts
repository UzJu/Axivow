import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { removeBootPlaceholder } from './bootPlaceholder';

const BOOT_ID = 'axivow-boot';

let root: HTMLDivElement;

function insertBoot(): HTMLDivElement {
  const boot = document.createElement('div');
  boot.id = BOOT_ID;
  document.body.appendChild(boot);
  return boot;
}

async function expectBootRemoved() {
  await vi.waitFor(
    () => {
      expect(document.getElementById(BOOT_ID)).toBeNull();
    },
    { timeout: 2000 },
  );
}

beforeEach(() => {
  for (const existing of document.querySelectorAll('#root')) {
    existing.remove();
  }
  document.getElementById(BOOT_ID)?.remove();
  root = document.createElement('div');
  root.id = 'root';
  document.body.appendChild(root);
});

afterEach(() => {
  document.getElementById(BOOT_ID)?.remove();
  root.remove();
});

describe('removeBootPlaceholder', () => {
  // 回归：loading.js 是异步脚本，占位可能在 global.tsx 检查之后才插入。
  it('占位晚于初始化插入时，内容就绪后仍会移除', async () => {
    removeBootPlaceholder();
    insertBoot();
    expect(document.getElementById(BOOT_ID)).not.toBeNull();

    root.textContent = '控制台内容';
    await expectBootRemoved();
  });

  it('占位已存在时，内容就绪后移除', async () => {
    insertBoot();
    root.textContent = '控制台内容';
    removeBootPlaceholder();
    await expectBootRemoved();
  });

  it('路由加载态未结束时保留占位，结束后移除', async () => {
    insertBoot();
    const loading = document.createElement('div');
    loading.className = 'axivow-route-loading';
    root.append(loading, '正在加载');
    removeBootPlaceholder();

    await new Promise((resolve) => setTimeout(resolve, 250));
    expect(document.getElementById(BOOT_ID)).not.toBeNull();

    loading.remove();
    await expectBootRemoved();
  });
});
