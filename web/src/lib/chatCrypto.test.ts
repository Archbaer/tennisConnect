import { beforeAll, describe, expect, it } from 'vitest';
import {
  b64decode,
  b64encode,
  isChatCryptoSupported,
  padEnvelope,
  unpadEnvelope,
  verifyFranking
} from './chatCrypto';

// Node exposes WebCrypto; jsdom may not provide all sub-algorithms
// (X25519/Ed25519). Tests that need them skip when unavailable.
beforeAll(() => {
  if (!globalThis.crypto?.subtle) {
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    (globalThis as any).crypto = (globalThis as any).crypto ?? {};
  }
});

describe('base64url', () => {
  it('round-trips bytes', () => {
    const bytes = new Uint8Array([0, 1, 250, 251, 252, 253, 254, 255]);
    expect(b64decode(b64encode(bytes))).toEqual(bytes);
  });
});

describe('padding', () => {
  it('pads to a fixed bucket and round-trips', () => {
    const padded = padEnvelope('See you Tuesday evening!');
    expect(padded.length).toBe(256);
    expect(unpadEnvelope(padded)).toBe('See you Tuesday evening!');
  });

  it('uses the exact bucket when text fits exactly', () => {
    const text = 'x'.repeat(254);
    const padded = padEnvelope(text);
    expect(padded.length).toBe(256);
    expect(unpadEnvelope(padded)).toBe(text);
  });
});

describe('franking verification', () => {
  it('verifies a signature over the ciphertext and rejects tampering', async () => {
    if (!isChatCryptoSupported()) return;
    let supported = true;
    try {
      await crypto.subtle.generateKey({ name: 'Ed25519' }, true, ['sign', 'verify']);
      await crypto.subtle.generateKey({ name: 'X25519' }, true, ['deriveBits']);
    } catch {
      supported = false;
    }
    if (!supported) return;

    const { createIdentity, sealMessage } = await import('./chatCrypto');
    const created = await createIdentity('a calm blue river runs home');
    const { unlockIdentity } = await import('./chatCrypto');
    const unlocked = await unlockIdentity('a calm blue river runs home');
    const partner = await createIdentity('another quiet safeword here');

    const sealed = await sealMessage({
      unlocked,
      partnerEncryptionPublicKey: partner.identity.encryptionPublicKey,
      matchId: 'match-1',
      senderId: 'user-a',
      seq: 0,
      text: 'hello'
    });

    const ok = await verifyFranking({
      signingPublicKeyB64: created.identity.signingPublicKey,
      matchId: 'match-1',
      senderId: 'user-a',
      seq: 0,
      clientTs: sealed.clientTs,
      ciphertext: sealed.ciphertext,
      signature: sealed.frankSig
    });
    expect(ok).toBe(true);

    const tampered = await verifyFranking({
      signingPublicKeyB64: created.identity.signingPublicKey,
      matchId: 'match-1',
      senderId: 'user-a',
      seq: 0,
      clientTs: sealed.clientTs,
      ciphertext: new Uint8Array([...sealed.ciphertext.slice(0, -1), sealed.ciphertext.at(-1)! ^ 1]),
      signature: sealed.frankSig
    });
    expect(tampered).toBe(false);
  });
});

describe('canonFrankTs', () => {
  it('matches Go RFC3339Nano trimming', async () => {
    const { canonFrankTs } = await import('./chatCrypto');
    expect(canonFrankTs('2026-12-10T00:00:00.000Z')).toBe('2026-12-10T00:00:00Z');
    expect(canonFrankTs('2026-12-10T00:00:00.120Z')).toBe('2026-12-10T00:00:00.12Z');
    expect(canonFrankTs('2026-12-10T00:00:00.123Z')).toBe('2026-12-10T00:00:00.123Z');
    expect(canonFrankTs('2026-12-10T00:00:00Z')).toBe('2026-12-10T00:00:00Z');
  });
});
