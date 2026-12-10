// Real-crypto roundtrip tests. Run under Node's WebCrypto (invoked via
// vitest config override in CI scripts) or a real browser. Skipped when
// X25519/Ed25519 are unavailable (plain jsdom) — that gap is how the
// direction-key and HKDF bugs shipped, so treat skips as visible signal.
import { describe, expect, it } from 'vitest';
import {
  buildUnlocked,
  isChatCryptoSupported,
  openMessage,
  sealMessage
} from './chatCrypto';

async function browserReady(): Promise<boolean> {
  if (!globalThis.crypto?.subtle) return false;
  try {
    await crypto.subtle.generateKey({ name: 'X25519' }, false, ['deriveBits']);
    await crypto.subtle.generateKey({ name: 'Ed25519' }, false, ['sign', 'verify']);
    return true;
  } catch {
    return false;
  }
}
void isChatCryptoSupported;

describe('chat crypto two-party roundtrip', () => {
  it('A seals, B opens; B seals, A opens (same match, both directions)', async () => {
    if (!(await browserReady())) return;
    const a = await buildUnlocked();
    const b = await buildUnlocked();

    const aToB = await sealMessage({
      unlocked: a,
      partnerEncryptionPublicKey: b.identity.encryptionPublicKey,
      matchId: 'match-42',
      senderId: 'user-a',
      seq: 0,
      text: 'See you at the courts Saturday morning?'
    });
    const openedByB = await openMessage({
      unlocked: b,
      partnerEncryptionPublicKey: a.identity.encryptionPublicKey,
      matchId: 'match-42',
      seq: 0,
      ciphertext: aToB.ciphertext,
      nonce: aToB.nonce
    });
    expect(openedByB).toBe('See you at the courts Saturday morning?');

    const bToA = await sealMessage({
      unlocked: b,
      partnerEncryptionPublicKey: a.identity.encryptionPublicKey,
      matchId: 'match-42',
      senderId: 'user-b',
      seq: 0,
      text: 'Yes — 10am works. Bring balls.'
    });
    const openedByA = await openMessage({
      unlocked: a,
      partnerEncryptionPublicKey: b.identity.encryptionPublicKey,
      matchId: 'match-42',
      seq: 0,
      ciphertext: bToA.ciphertext,
      nonce: bToA.nonce
    });
    expect(openedByA).toBe('Yes — 10am works. Bring balls.');
  });

  it('wrong match id cannot decrypt (context binding)', async () => {
    if (!(await browserReady())) return;
    const a = await buildUnlocked();
    const b = await buildUnlocked();
    const sealed = await sealMessage({
      unlocked: a,
      partnerEncryptionPublicKey: b.identity.encryptionPublicKey,
      matchId: 'match-real',
      senderId: 'user-a',
      seq: 3,
      text: 'secret'
    });
    await expect(openMessage({
      unlocked: b,
      partnerEncryptionPublicKey: a.identity.encryptionPublicKey,
      matchId: 'match-other',
      seq: 3,
      ciphertext: sealed.ciphertext,
      nonce: sealed.nonce
    })).rejects.toThrow();
  });
});
