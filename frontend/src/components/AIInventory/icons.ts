// Resolved via dashboard-icons MCP match_icons/get_icon (2026-10-31).
// Vendored from the returned CDN URLs so self-hosted consoles work offline.
export const agentIcons: Record<
  string,
  {
    url: string;
    source: string;
    upstreamUrl: string;
    license: {
      name: string;
      url: string | null;
      attribution: string | null;
      source_url: string | null;
      guidelines_url: string | null;
      provider: string;
      provider_url: string;
    } | null;
  }
> = {
  codex: {
    url: '/icons/agents/codex.svg',
    upstreamUrl:
      'https://cdn.jsdelivr.net/npm/@lobehub/icons-static-svg@latest/icons/codex-color.svg',
    source: 'lobehub',
    license: {
      name: 'MIT',
      url: 'https://github.com/lobehub/lobe-icons/blob/master/LICENSE',
      attribution: 'Icons by LobeHub (MIT)',
      source_url: 'https://lobehub.com/icons/codex',
      guidelines_url: null,
      provider: 'LobeHub',
      provider_url: 'https://lobehub.com/icons',
    },
  },
  cursor: {
    url: '/icons/agents/cursor.svg',
    upstreamUrl:
      'https://cdn.jsdelivr.net/npm/@lobehub/icons-static-svg@latest/icons/cursor.svg',
    source: 'lobehub',
    license: {
      name: 'MIT',
      url: 'https://github.com/lobehub/lobe-icons/blob/master/LICENSE',
      attribution: 'Icons by LobeHub (MIT)',
      source_url: 'https://lobehub.com/icons/cursor',
      guidelines_url: null,
      provider: 'LobeHub',
      provider_url: 'https://lobehub.com/icons',
    },
  },
  'gemini-cli': {
    url: '/icons/agents/gemini-cli.svg',
    upstreamUrl:
      'https://cdn.jsdelivr.net/npm/@lobehub/icons-static-svg@latest/icons/geminicli-color.svg',
    source: 'lobehub',
    license: {
      name: 'MIT',
      url: 'https://github.com/lobehub/lobe-icons/blob/master/LICENSE',
      attribution: 'Icons by LobeHub (MIT)',
      source_url: 'https://lobehub.com/icons/geminicli',
      guidelines_url: null,
      provider: 'LobeHub',
      provider_url: 'https://lobehub.com/icons',
    },
  },
  openclaw: {
    url: '/icons/agents/openclaw.svg',
    upstreamUrl:
      'https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/svg/openclaw.svg',
    source: 'native',
    license: null,
  },
  'claude-code': {
    url: '/icons/agents/claude-code.svg',
    upstreamUrl:
      'https://cdn.jsdelivr.net/npm/@lobehub/icons-static-svg@latest/icons/claude-color.svg',
    source: 'lobehub',
    license: {
      name: 'MIT',
      url: 'https://github.com/lobehub/lobe-icons/blob/master/LICENSE',
      attribution: 'Icons by LobeHub (MIT)',
      source_url: 'https://lobehub.com/icons/claude',
      guidelines_url: null,
      provider: 'LobeHub',
      provider_url: 'https://lobehub.com/icons',
    },
  },
  hermes: {
    url: '/icons/agents/hermes.svg',
    upstreamUrl:
      'https://cdn.jsdelivr.net/npm/@lobehub/icons-static-svg@latest/icons/hermesagent.svg',
    source: 'lobehub',
    license: {
      name: 'MIT',
      url: 'https://github.com/lobehub/lobe-icons/blob/master/LICENSE',
      attribution: 'Icons by LobeHub (MIT)',
      source_url: 'https://lobehub.com/icons/hermesagent',
      guidelines_url: null,
      provider: 'LobeHub',
      provider_url: 'https://lobehub.com/icons',
    },
  },
};
