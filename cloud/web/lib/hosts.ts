import type { SupabaseClient } from '@supabase/supabase-js';
import { slugifyHostName } from './crypto';

/**
 * Returns the host's existing slug if already assigned, otherwise generates
 * a unique URL-safe slug for (user_id, slug) based on the host's name.
 */
export async function resolveHostSlug(
  admin: SupabaseClient,
  userId: string,
  hostId: string,
  name: string,
): Promise<string> {
  const { data: rows } = await admin
    .from('hosts')
    .select('host_id, slug')
    .eq('user_id', userId);

  const taken = new Set<string>(['security']);
  for (const row of rows || []) {
    if (row.host_id === hostId && row.slug && row.slug !== 'security') {
      return row.slug;
    }
    if (row.slug) {
      taken.add(row.slug);
    }
  }

  const base = slugifyHostName(name, hostId);
  if (!taken.has(base)) return base;
  for (let i = 2; i < 1000; i++) {
    const candidate = `${base.slice(0, 44)}-${i}`;
    if (!taken.has(candidate)) return candidate;
  }
  return `${base.slice(0, 36)}-${hostId.toLowerCase().slice(0, 8)}`;
}
