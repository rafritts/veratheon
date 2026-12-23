import { NextResponse } from 'next/server';

export function GET() {
  return NextResponse.json({
    product: 'veratheon',
    repo: 'https://github.com/rafritts/veratheon-tyrant',
    install_url: 'https://veratheon.com/install',
    default_port: 8372,
    license: 'ELv2',
  });
}
