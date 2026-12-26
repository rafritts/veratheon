import { randomBytes } from 'node:crypto';
import type { SupabaseClient, User } from '@supabase/supabase-js';
import { createAdminClient } from '@/lib/supabase/admin';
import { sha256Hex } from '@/lib/crypto';

export interface MfaStatus {
  currentLevel: 'aal1' | 'aal2' | null;
  nextLevel: 'aal1' | 'aal2' | null;
  hasMfa: boolean;
  requiresChallenge: boolean;
  verifiedTotpFactors: Array<{
    id: string;
    friendlyName: string;
    createdAt: string;
  }>;
}

const RECOVERY_ALPHABET = 'ABCDEFGHJKLMNPQRSTUVWXYZ23456789';
export const RECOVERY_CODE_COUNT = 8;

function parseAal(v: string | null | undefined): 'aal1' | 'aal2' | null {
  if (v === 'aal2') return 'aal2';
  if (v === 'aal1') return 'aal1';
  return null;
}

/**
 * Computes authoritative MFA assurance state for a server-verified `user`
 * (always call `supabase.auth.getUser()` before calling this).
 */
export async function getMfaStatus(supabase: SupabaseClient, user: User): Promise<MfaStatus> {
  const verifiedTotpFactors = (user.factors ?? [])
    .filter((f) => f.factor_type === 'totp' && f.status === 'verified')
    .map((f) => ({
      id: f.id,
      friendlyName: f.friendly_name || 'Authenticator app',
      createdAt: f.created_at,
    }));

  const { data: aalData } = await supabase.auth.mfa.getAuthenticatorAssuranceLevel();
  const currentLevel = parseAal(aalData?.currentLevel);
  const parsedNext = parseAal(aalData?.nextLevel);
  const hasMfa = verifiedTotpFactors.length > 0 || parsedNext === 'aal2';
  const nextLevel: 'aal1' | 'aal2' | null = hasMfa ? 'aal2' : (parsedNext ?? currentLevel);
  const requiresChallenge = hasMfa && currentLevel !== 'aal2';

  return {
    currentLevel,
    nextLevel,
    hasMfa,
    requiresChallenge,
    verifiedTotpFactors,
  };
}

export async function isMfaPromptDismissed(userId: string): Promise<boolean> {
  const admin = createAdminClient();
  const { data } = await admin
    .from('profiles')
    .select('mfa_prompt_dismissed_at')
    .eq('id', userId)
    .maybeSingle();
  return Boolean(data?.mfa_prompt_dismissed_at);
}

export async function setMfaPromptDismissed(user: User, dismissed: boolean): Promise<void> {
  const admin = createAdminClient();
  const now = new Date().toISOString();
  const val = dismissed ? now : null;
  const { data: updated, error: updErr } = await admin
    .from('profiles')
    .update({ mfa_prompt_dismissed_at: val, updated_at: now })
    .eq('id', user.id)
    .select('id')
    .maybeSingle();
  if (updErr) {
    throw new Error('Could not update profile preference');
  }
  if (updated) {
    return;
  }
  const displayName =
    (typeof user.user_metadata?.full_name === 'string' && user.user_metadata.full_name) ||
    (typeof user.user_metadata?.user_name === 'string' && user.user_metadata.user_name) ||
    (user.email ? user.email.split('@')[0] : '');

  const { error: insErr } = await admin.from('profiles').upsert(
    {
      id: user.id,
      email: user.email ?? null,
      display_name: displayName,
      mfa_prompt_dismissed_at: val,
      updated_at: now,
    },
    { onConflict: 'id' },
  );
  if (insErr) {
    throw new Error('Could not save profile preference');
  }
}

export function normalizeRecoveryCode(raw: string): string {
  return raw.toUpperCase().replace(/[^A-Z0-9]/g, '');
}

export function hashRecoveryCode(userId: string, code: string): string {
  return sha256Hex(`${userId}:${normalizeRecoveryCode(code)}`);
}

export function generateRecoveryCodes(count = RECOVERY_CODE_COUNT): string[] {
  const codes: string[] = [];
  for (let i = 0; i < count; i++) {
    const buf = randomBytes(10);
    let part = '';
    for (let j = 0; j < 10; j++) {
      if (j === 5) part += '-';
      part += RECOVERY_ALPHABET[buf[j] % RECOVERY_ALPHABET.length];
    }
    codes.push(part);
  }
  return codes;
}

export async function countUnusedRecoveryCodes(userId: string): Promise<number> {
  const admin = createAdminClient();
  const { count } = await admin
    .from('mfa_recovery_codes')
    .select('id', { count: 'exact', head: true })
    .eq('user_id', userId)
    .is('used_at', null);
  return count ?? 0;
}

export async function replaceRecoveryCodes(userId: string): Promise<string[]> {
  const admin = createAdminClient();
  const codes = generateRecoveryCodes(RECOVERY_CODE_COUNT);
  const hashes = codes.map((c) => hashRecoveryCode(userId, c));

  const { error } = await admin.rpc('replace_mfa_recovery_codes', {
    p_user_id: userId,
    p_code_hashes: hashes,
  });
  if (error) {
    throw new Error('Could not rotate recovery codes');
  }

  return codes;
}

export async function deleteAllRecoveryCodes(userId: string): Promise<void> {
  const admin = createAdminClient();
  const { error } = await admin.from('mfa_recovery_codes').delete().eq('user_id', userId);
  if (error) {
    throw new Error('Could not clear recovery codes');
  }
}
