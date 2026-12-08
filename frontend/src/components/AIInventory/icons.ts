// Resolved via dashboard-icons MCP and its LobeHub/dashboard-icons catalogues.
// SVGs are vendored under public/icons/agents so self-hosted consoles work offline.
type IconLicense = {
  name: string;
  url: string | null;
  attribution: string | null;
  source_url: string | null;
  guidelines_url: string | null;
  provider: string;
  provider_url: string;
};

export type AgentIcon = {
  url: string;
  source: string;
  upstreamUrl: string;
  license: IconLicense | null;
};

const LOBE_LICENSE: IconLicense = {
  name: 'MIT',
  url: 'https://github.com/lobehub/lobe-icons/blob/master/LICENSE',
  attribution: 'Icons by LobeHub (MIT)',
  source_url: null,
  guidelines_url: null,
  provider: 'LobeHub',
  provider_url: 'https://lobehub.com/icons',
};

function lobe(url: string, source: string, sourceUrl: string): AgentIcon {
  return {
    url,
    upstreamUrl: `https://cdn.jsdelivr.net/npm/@lobehub/icons-static-svg@latest/icons/${source}.svg`,
    source: 'lobehub',
    license: { ...LOBE_LICENSE, source_url: sourceUrl },
  };
}

export const agentIcons: Record<string, AgentIcon> = {
  'claude-code': lobe(
    '/icons/agents/claude-code.svg',
    'claudecode-color',
    'https://lobehub.com/icons/claudecode',
  ),
  codex: lobe(
    '/icons/agents/codex.svg',
    'codex-color',
    'https://lobehub.com/icons/codex',
  ),
  cursor: lobe(
    '/icons/agents/cursor.svg',
    'cursor',
    'https://lobehub.com/icons/cursor',
  ),
  'gemini-cli': lobe(
    '/icons/agents/gemini-cli.svg',
    'geminicli-color',
    'https://lobehub.com/icons/geminicli',
  ),
  hermes: lobe(
    '/icons/agents/hermes.svg',
    'hermesagent',
    'https://lobehub.com/icons/hermesagent',
  ),
  qwen: lobe(
    '/icons/agents/qwen.svg',
    'qwen-color',
    'https://lobehub.com/icons/qwen',
  ),
  qoder: lobe(
    '/icons/agents/qoder.svg',
    'qoder-color',
    'https://lobehub.com/icons/qoder',
  ),
  'qoder-cn': lobe(
    '/icons/agents/qoder.svg',
    'qoder-color',
    'https://lobehub.com/icons/qoder',
  ),
  cline: lobe(
    '/icons/agents/cline.svg',
    'cline',
    'https://lobehub.com/icons/cline',
  ),
  kilocode: lobe(
    '/icons/agents/kilocode.svg',
    'kilocode',
    'https://lobehub.com/icons/kilocode',
  ),
  kimi: lobe(
    '/icons/agents/kimi.svg',
    'kimi-color',
    'https://lobehub.com/icons/kimi',
  ),
  kiro: lobe(
    '/icons/agents/kiro.svg',
    'kiro-color',
    'https://lobehub.com/icons/kiro',
  ),
  junie: lobe(
    '/icons/agents/junie.svg',
    'junie-color',
    'https://lobehub.com/icons/junie',
  ),
  goose: lobe(
    '/icons/agents/goose.svg',
    'goose',
    'https://lobehub.com/icons/goose',
  ),
  windsurf: lobe(
    '/icons/agents/windsurf.svg',
    'windsurf',
    'https://lobehub.com/icons/windsurf',
  ),
  trae: lobe(
    '/icons/agents/trae.svg',
    'trae-color',
    'https://lobehub.com/icons/trae',
  ),
  roocode: lobe(
    '/icons/agents/roocode.svg',
    'roocode',
    'https://lobehub.com/icons/roocode',
  ),
  opencode: lobe(
    '/icons/agents/opencode.svg',
    'opencode',
    'https://lobehub.com/icons/opencode',
  ),
  pi: lobe('/icons/agents/pi.svg', 'pi', 'https://lobehub.com/icons/pi'),
  workbuddy: lobe(
    '/icons/agents/workbuddy.svg',
    'workbuddy-color',
    'https://lobehub.com/icons/workbuddy',
  ),
  mimo: lobe(
    '/icons/agents/mimo.svg',
    'xiaomimimo',
    'https://lobehub.com/icons/xiaomimimo',
  ),
  grok: lobe(
    '/icons/agents/grok.svg',
    'grok',
    'https://lobehub.com/icons/grok',
  ),
  mistral: lobe(
    '/icons/agents/mistral.svg',
    'mistral-color',
    'https://lobehub.com/icons/mistral',
  ),
  moonshot: lobe(
    '/icons/agents/moonshot.svg',
    'moonshot',
    'https://lobehub.com/icons/moonshot',
  ),
  openai: lobe(
    '/icons/agents/openai.svg',
    'openai',
    'https://lobehub.com/icons/openai',
  ),
  anthropic: lobe(
    '/icons/agents/anthropic.svg',
    'anthropic',
    'https://lobehub.com/icons/anthropic',
  ),
  gemini: lobe(
    '/icons/agents/gemini.svg',
    'gemini-color',
    'https://lobehub.com/icons/gemini',
  ),
  openclaw: {
    url: '/icons/agents/openclaw.svg',
    upstreamUrl:
      'https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/svg/openclaw.svg',
    source: 'native',
    license: null,
  },
  'deepseek-harness': lobe(
    '/icons/agents/deepseek.svg',
    'deepseek-color',
    'https://lobehub.com/icons/deepseek',
  ),
  antigravity: {
    url: '/icons/agents/antigravity.svg',
    upstreamUrl: '/icons/agents/antigravity.svg',
    source: 'native',
    license: null,
  },
};
