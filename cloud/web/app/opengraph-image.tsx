import { OG_SIZE, renderOgCard } from '@/lib/og';

export const alt = 'Veratheon — Self-Hosted tmux Web UI & MCP Server';
export const size = OG_SIZE;
export const contentType = 'image/png';

export default function OpenGraphImage() {
  return renderOgCard({
    eyebrow: 'Single Go binary · Real tmux · Tailscale',
    title: 'tmux you want to use — from any browser or phone.',
    description:
      'Self-hosted web terminal multiplexer and 7-verb MCP server. Zero cloud relay — your terminals, files, and keys stay on your hardware.',
    footerLeft: 'curl -fsSL https://veratheon.com/install | sh',
    footerRight: 'veratheon.com',
  });
}
