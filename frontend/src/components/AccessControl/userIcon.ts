/**
 * 账号头像素材：dashboard-icons 中的技术/服务图标（已下载到 public/user-icons）。
 * 每个账号按 id 稳定映射到一个图标，创建后不会随渲染变化，看起来像随机分配。
 */
const USER_ICONS = [
  'ansible',
  'arch-linux',
  'cloudflare',
  'docker',
  'elasticsearch',
  'firefox',
  'github',
  'gitlab',
  'grafana',
  'home-assistant',
  'jellyfin',
  'kubernetes',
  'minio',
  'n8n',
  'nextcloud',
  'nginx',
  'ollama',
  'pi-hole',
  'plex',
  'postgresql',
  'prometheus',
  'proxmox',
  'raspberry-pi',
  'redis',
  'syncthing',
  'tailscale',
  'terraform',
  'vaultwarden',
  'wireguard',
];

/** FNV-1a：把账号标识转换成稳定的索引。 */
function hashSeed(seed: string) {
  let hash = 0x811c9dc5;
  for (let index = 0; index < seed.length; index += 1) {
    hash ^= seed.charCodeAt(index);
    hash = Math.imul(hash, 0x01000193) >>> 0;
  }
  return hash;
}

export function userIconSrc(seed: string) {
  const key = seed || 'guest';
  return `/user-icons/${USER_ICONS[hashSeed(key) % USER_ICONS.length]}.svg`;
}
