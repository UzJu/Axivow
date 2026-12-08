/**
 * 安全执行 `max openapi` 的包装脚本
 * 执行 npm run openapi 运行此脚本
 *
 * 背景：src/services/ant-design-pro/api.ts 是手写的 Axivow API 客户端，
 * 不是 OpenAPI 生成物。`max openapi` 会把该目录整体视为生成目录，
 * 可能覆盖 api.ts。
 *
 * 本脚本的职责：
 * 1. 运行前备份 api.ts（若存在）
 * 2. 执行 `max openapi`（优先本地 node_modules/.bin/max，找不到回退 npx max openapi）
 * 3. 生成结束后若 api.ts 被修改或删除，恢复备份并给出警告
 */

const { spawnSync } = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');

const rootDir = path.resolve(__dirname, '..');
const apiRelativePath = 'src/services/ant-design-pro/api.ts';
const apiFilePath = path.join(rootDir, apiRelativePath);
const restoreWarning = `已恢复手写的 ${apiRelativePath}，生成命令不得覆盖该文件`;

// 备份手写的 api.ts（不存在时备份为 null，不做恢复）
let backup = null;
try {
  backup = fs.readFileSync(apiFilePath);
} catch (error) {
  if (error.code !== 'ENOENT') {
    console.error(`无法读取 ${apiRelativePath}，已中止以免丢失手写代码：${error.message}`);
    process.exit(1);
  }
}

// api.ts 被修改或删除时恢复备份，返回是否发生了恢复
function restoreIfChanged() {
  if (backup === null) {
    return false;
  }
  let current = null;
  try {
    current = fs.readFileSync(apiFilePath);
  } catch (error) {
    if (error.code !== 'ENOENT') {
      console.error(`无法检查 ${apiRelativePath} 是否被修改：${error.message}`);
      process.exit(1);
    }
  }
  if (current !== null && current.equals(backup)) {
    return false;
  }
  fs.writeFileSync(apiFilePath, backup);
  console.error(restoreWarning);
  return true;
}

const isWindows = process.platform === 'win32';
const localMax = path.join(
  rootDir,
  'node_modules',
  '.bin',
  isWindows ? 'max.cmd' : 'max',
);

const hasLocalMax = fs.existsSync(localMax);
const result = hasLocalMax
  ? spawnSync(localMax, ['openapi'], {
      cwd: rootDir,
      stdio: 'inherit',
      shell: isWindows,
    })
  : spawnSync('npx', ['max', 'openapi'], {
      cwd: rootDir,
      stdio: 'inherit',
      shell: isWindows,
    });

if (result.error) {
  console.error(`执行 max openapi 失败：${result.error.message}`);
  restoreIfChanged();
  process.exit(1);
}

if (result.status !== 0) {
  const code = result.status ?? 1;
  console.error(`max openapi 执行失败（退出码 ${code}）`);
  restoreIfChanged();
  process.exit(code);
}

restoreIfChanged();
