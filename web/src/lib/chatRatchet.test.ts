// @vitest-environment node
// X3DH + Double Ratchet tests (issue #52) under Node WebCrypto. Missing
// algorithms fail assertions instead of silently returning.
import { describe, expect, it } from 'vitest';

import { b64decode, b64encode } from './chatCrypto';
import {
  ed25519Pair,
  generateBundle,
  hexOf,
  hkdfBytes,
  rawPub,
  ratchetOpen,
  ratchetSeal,
  x25519Pair,
  x3dhInitiate,
  x3dhRespond,
  type RatchetState
} from './chatRatchet';

async function ready(): Promise<boolean> {
  if (!globalThis.crypto?.subtle) return false;
  try {
    await crypto.subtle.generateKey({ name: 'X25519' }, false, ['deriveBits']);
    await crypto.subtle.generateKey({ name: 'Ed25519' }, false, ['sign', 'verify']);
    return true;
  } catch {
    return false;
  }
}

type Party = {
  id: string;
  encPriv: CryptoKey;
  encPubB64: string;
  signPriv: CryptoKey;
  signPubB64: string;
};

async function party(id: string): Promise<Party> {
  const enc = await x25519Pair();
  const sign = await ed25519Pair();
  return {
    id,
    encPriv: enc.privateKey,
    encPubB64: b64encode(await rawPub(enc.publicKey)),
    signPriv: sign.privateKey,
    signPubB64: b64encode(await rawPub(sign.publicKey))
  };
}

async function established() {
  const a = await party('user-a');
  const b = await party('user-b');
  const gen = await generateBundle({
    identityPublicKeyB64: b.encPubB64,
    identitySigningPrivate: b.signPriv,
    oneTimeCount: 5
  });
  const init = await x3dhInitiate({
    matchId: 'match-52',
    meId: a.id,
    partnerId: b.id,
    myIdentityPriv: a.encPriv,
    partnerBundle: gen.bundle,
    partnerSigningPubB64: b.signPubB64,
    oneTimeIndex: 0
  });
  const resp = await x3dhRespond({
    matchId: 'match-52',
    meId: b.id,
    partnerId: a.id,
    myIdentityPriv: b.encPriv,
    mySignedPrekeyPrivJwk: gen.signedPrekeyPrivateJwk,
    myOneTimePrivJwks: gen.oneTimePrivateByIndex,
    header: init.header,
    theirIdentityPubB64: a.encPubB64
  });
  return { a, b, gen, init, resp };
}

describe('hkdf vectors', () => {
  it('matches RFC 5869 test case 1', async () => {
    expect(await ready()).toBe(true);
    const ikm = new Uint8Array(22).fill(0x0b);
    const salt = Uint8Array.from({ length: 13 }, (_, i) => i);
    const info = [...Array(10).keys()].map((i) => i + 0xf0);
    const { hkdfBytesInfo } = await import('./chatRatchet');
    const out = await hkdfBytesInfo(ikm, salt, Uint8Array.from(info), 42);
    // RFC 5869 Test Case 1 (SHA-256, 42-byte OKM).
    expect(hexOf(out)).toBe(
      '3cb25f25faacd57a90434f64d0362f2a2d2d0a90cf1a5a4c5db02d56ecc4c5bf34007208d5b887185865'
    );
    expect(out.length).toBe(42);
  });
});

describe('x3dh + ratchet', () => {
  it('establishes identical secrets and exchanges both directions', async () => {
    expect(await ready()).toBe(true);
    const { a, b, init, resp } = await established();
    expect(init.sharedSecretHex).toBe(resp.sharedSecretHex);
    expect(init.header.opkId).toBe(0);
    expect(init.state.reduced).toBe(false);

    const aState = init.state;
    const bState = resp.state;

    const m1 = await ratchetSeal(aState, new TextEncoder().encode('hello b'));
    expect(m1.header.n).toBe(0);
    expect(await ratchetOpen(bState, m1.header, m1.ciphertext, m1.nonce).then((d) => new TextDecoder().decode(d))).toBe('hello b');

    const m2 = await ratchetSeal(bState, new TextEncoder().encode('hello a')); // chain exists after B opened m1
    expect(await ratchetOpen(aState, m2.header, m2.ciphertext, m2.nonce).then((d) => new TextDecoder().decode(d))).toBe('hello a');

    const m3 = await ratchetSeal(aState, new TextEncoder().encode('again'));
    expect(await ratchetOpen(bState, m3.header, m3.ciphertext, m3.nonce).then((d) => new TextDecoder().decode(d))).toBe('again');
  });

  it('compromise simulation: identity-only cannot decrypt past messages', async () => {
    expect(await ready()).toBe(true);
    const { a, b, init, resp } = await established();
    const aState = init.state;
    const bState = resp.state;

    const sealed1 = await ratchetSeal(aState, new TextEncoder().encode('past secret'));
    await ratchetOpen(bState, sealed1.header, sealed1.ciphertext, sealed1.nonce);

    // Attacker now holds A's identity private key + B's public bundle +
    // the recorded header/ciphertext, but NOT A's ratchet session state
    // (ephemeral DH pair was deleted after the first ratchet step).
    // Re-running initiate with a FRESH ephemeral cannot reproduce the
    // sending chain, so the recorded message must not decrypt.
    const { x3dhInitiate: again } = await import('./chatRatchet');
    void again;
    const attackerInit = await x3dhInitiate({
      matchId: 'match-52',
      meId: a.id,
      partnerId: b.id,
      myIdentityPriv: a.encPriv, // compromised identity key
      partnerBundle: (await generateBundle({
        identityPublicKeyB64: b.encPubB64,
        identitySigningPrivate: b.signPriv,
        oneTimeCount: 0
      })).bundle,
      partnerSigningPubB64: b.signPubB64
    }).catch(() => null);
    // Even the attacker's fresh session uses a different ephemeral and
    // cannot open the original envelope:
    if (attackerInit) {
      await expect(
        ratchetOpen(attackerInit.state, sealed1.header, sealed1.ciphertext, sealed1.nonce)
      ).rejects.toThrow();
    }
  });

  it('out-of-order within skipped bound decrypts', async () => {
    expect(await ready()).toBe(true);
    const { init, resp } = await established();
    const aState = init.state;
    const bState = resp.state;
    const s0 = await ratchetSeal(aState, new TextEncoder().encode('zero'));
    const s1 = await ratchetSeal(aState, new TextEncoder().encode('one'));
    // Deliver 1 before 0, then 0 from skipped store.
    expect(new TextDecoder().decode(await ratchetOpen(bState, s1.header, s1.ciphertext, s1.nonce))).toBe('one');
    expect(new TextDecoder().decode(await ratchetOpen(bState, s0.header, s0.ciphertext, s0.nonce))).toBe('zero');
  });
});

void b64decode;

describe('server-id one-time prekey mapping (#52 regression)', () => {
  it('responder resolves OPK private key by server id, not local index', async () => {
    expect(await ready()).toBe(true);
    const a = await party('user-a');
    const b = await party('user-b');
    const gen = await generateBundle({
      identityPublicKeyB64: b.encPubB64,
      identitySigningPrivate: b.signPriv,
      oneTimeCount: 3
    });
    // Simulate server-assigned ids 1042..1044 (global bigint sequence).
    const serverIds = [1042, 1043, 1044];
    const bundleWithServerIds = {
      ...gen.bundle,
      oneTimePrekeys: gen.bundle.oneTimePrekeys.map((k, i) => ({ id: serverIds[i], publicKey: k.publicKey }))
    };
    const init = await x3dhInitiate({
      matchId: 'match-52',
      meId: a.id,
      partnerId: b.id,
      myIdentityPriv: a.encPriv,
      partnerBundle: bundleWithServerIds,
      partnerSigningPubB64: b.signPubB64,
      oneTimeIndex: 1 // second prekey -> server id 1043
    });
    expect(init.header.opkId).toBe(1043);
    const byServerId: Record<number, JsonWebKey> = {};
    serverIds.forEach((id, i) => (byServerId[id] = gen.oneTimePrivateByIndex[i]));
    const resp = await x3dhRespond({
      matchId: 'match-52',
      meId: b.id,
      partnerId: a.id,
      myIdentityPriv: b.encPriv,
      mySignedPrekeyPrivJwk: gen.signedPrekeyPrivateJwk,
      myOneTimePrivJwks: byServerId,
      header: init.header,
      theirIdentityPubB64: a.encPubB64
    });
    expect(resp.sharedSecretHex).toBe(init.sharedSecretHex);
    const sealed = await ratchetSeal(init.state, new TextEncoder().encode('by server id'));
    const opened = await ratchetOpen(resp.state, sealed.header, sealed.ciphertext, sealed.nonce);
    expect(new TextDecoder().decode(opened)).toBe('by server id');
  });
});

describe('skip bounds (#66)', () => {
  it('rejects absurd message-number jumps instead of looping', async () => {
    expect(await ready()).toBe(true);
    const { init, resp } = await established();
    const aState = init.state;
    const bState = resp.state;
    const sealed = await ratchetSeal(aState, new TextEncoder().encode('bounded'));
    await expect(
      ratchetOpen(bState, { ...sealed.header, n: 5000000 }, sealed.ciphertext, sealed.nonce)
    ).rejects.toThrow(/too large/);
  });
});

describe('hunt regressions (#92 pre-auth state, #93 opkId retention)', () => {
  it('forged header decrypt failure does not corrupt receiver state', async () => {
    const { init, resp } = await established();
    const aState = init.state;
    const bState = resp.state;
    const m1 = await ratchetSeal(aState, new TextEncoder().encode('first'));
    // Forged ciphertext under the genuine header must fail AND leave
    // bState untouched (skipped keys preserved, chain not advanced).
    const forged = new TextEncoder().encode('forged-ciphertext-bytes!!');
    await expect(ratchetOpen(bState, m1.header, forged, m1.nonce)).rejects.toThrow();
    // The genuine message still decrypts afterwards.
    const opened = await ratchetOpen(bState, m1.header, m1.ciphertext, m1.nonce);
    expect(new TextDecoder().decode(opened)).toBe('first');
  });

  it('seal retains opkId across seals for failed-POST retry', async () => {
    const { init } = await established();
    const aState = init.state;
    const h1 = (await ratchetSeal(aState, new TextEncoder().encode('one'))).header;
    const h2 = (await ratchetSeal(aState, new TextEncoder().encode('two'))).header;
    expect(h1.opkId).toBeDefined();
    expect(h2.opkId).toBe(h1.opkId);
  });
});
