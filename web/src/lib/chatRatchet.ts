// X3DH + Double Ratchet session crypto (issue #52).
//
// Pure WebCrypto, no dependencies. Session state is plain serializable
// data (base64url strings) so callers can persist it encrypted in
// IndexedDB; nothing here touches storage directly.
//
// Primitives: X25519 ECDH, Ed25519 (signed prekey), HKDF-SHA256, AES-256-GCM.
// KDF labels bind matchId + both user ids + direction (issue #52 note).
import { b64decode, b64encode } from './chatCrypto';

const enc = new TextEncoder();
const MAX_SKIPPED = 1000;
const F_PREFIX = new Uint8Array(32).fill(0xff);

export type KeyPair = { publicKey: CryptoKey; privateKey: CryptoKey };

export type PrekeyBundle = {
  identityPublicKey: string; // b64url X25519
  signedPrekeyPublicKey: string; // b64url X25519
  signedPrekeySignature: string; // b64url Ed25519 over raw SPK
  oneTimePrekeys: { id: number; publicKey: string }[];
};

export type RatchetHeader = {
  dhPub: string; // b64url current ratchet public key
  pn: number; // previous sending chain length
  n: number; // message number in current chain
  opkId?: number; // consumed one-time prekey (server id), first message only
  ephPub?: string; // X3DH ephemeral, first message only
};

export type RatchetState = {
  matchId: string;
  me: string;
  partner: string;
  rk: string; // b64url 32B root key
  cks?: string; // sending chain key
  ckr?: string; // receiving chain key
  dhsPrivJwk?: JsonWebKey;
  dhsPubB64?: string;
  dhrPubB64?: string;
  ns: number;
  nr: number;
  pn: number;
  skipped: Record<string, string>; // `${dhPub}:${n}` -> b64url message key
  opkId?: number;
  reduced: boolean;
};

export async function x25519Pair(): Promise<KeyPair> {
  return (await crypto.subtle.generateKey({ name: 'X25519' }, true, ['deriveBits'])) as KeyPair;
}
export async function ed25519Pair(): Promise<KeyPair> {
  return (await crypto.subtle.generateKey({ name: 'Ed25519' }, true, ['sign', 'verify'])) as KeyPair;
}
export async function rawPub(key: CryptoKey): Promise<Uint8Array> {
  return new Uint8Array(await crypto.subtle.exportKey('raw', key));
}
async function importXPub(b64: string): Promise<CryptoKey> {
  return crypto.subtle.importKey('raw', b64decode(b64) as BufferSource, { name: 'X25519' }, false, []);
}
async function dh(priv: CryptoKey, pubB64: string): Promise<Uint8Array> {
  const pub = await importXPub(pubB64);
  return new Uint8Array(await crypto.subtle.deriveBits({ name: 'X25519', public: pub }, priv, 256));
}
export async function hkdfBytes(ikm: Uint8Array, salt: Uint8Array, info: string, length = 32): Promise<Uint8Array> {
  return hkdfBytesInfo(ikm, salt, enc.encode(info), length);
}

export async function hkdfBytesInfo(ikm: Uint8Array, salt: Uint8Array, info: Uint8Array, length = 32): Promise<Uint8Array> {
  const material = await crypto.subtle.importKey('raw', ikm as BufferSource, 'HKDF', false, ['deriveBits']);
  const out = await crypto.subtle.deriveBits(
    { name: 'HKDF', hash: 'SHA-256', salt: salt as BufferSource, info: info as BufferSource },
    material,
    length * 8,
  );
  return new Uint8Array(out);
}
export function hexOf(bytes: Uint8Array): string {
  return [...bytes].map((b) => b.toString(16).padStart(2, '0')).join('');
}

// ---------- bundle generation ----------

export async function generateBundle(args: {
  identityPublicKeyB64: string;
  identitySigningPrivate: CryptoKey;
  oneTimeCount?: number;
}): Promise<{
  bundle: PrekeyBundle;
  signedPrekeyPrivateJwk: JsonWebKey;
  oneTimePrivateByIndex: JsonWebKey[];
}> {
  const spk = await x25519Pair();
  const spkPub = await rawPub(spk.publicKey);
  const sig = new Uint8Array(
    await crypto.subtle.sign('Ed25519', args.identitySigningPrivate, spkPub as BufferSource),
  );
  const count = args.oneTimeCount ?? 100;
  const oneTimePrekeys: { id: number; publicKey: string }[] = [];
  const oneTimePrivateByIndex: JsonWebKey[] = [];
  for (let i = 0; i < count; i++) {
    const opk = await x25519Pair();
    oneTimePrekeys.push({ id: i, publicKey: b64encode(await rawPub(opk.publicKey)) });
    oneTimePrivateByIndex.push(await crypto.subtle.exportKey('jwk', opk.privateKey));
  }
  return {
    bundle: {
      identityPublicKey: args.identityPublicKeyB64,
      signedPrekeyPublicKey: b64encode(spkPub),
      signedPrekeySignature: b64encode(sig),
      oneTimePrekeys,
    },
    signedPrekeyPrivateJwk: await crypto.subtle.exportKey('jwk', spk.privateKey),
    oneTimePrivateByIndex,
  };
}

async function verifySpk(bundle: PrekeyBundle, partnerSigningPubB64: string): Promise<void> {
  const verifyKey = await crypto.subtle.importKey(
    'raw', b64decode(partnerSigningPubB64) as BufferSource, { name: 'Ed25519' }, false, ['verify'],
  );
  const ok = await crypto.subtle.verify(
    'Ed25519', verifyKey,
    b64decode(bundle.signedPrekeySignature) as BufferSource,
    b64decode(bundle.signedPrekeyPublicKey) as BufferSource,
  );
  if (!ok) throw new Error('Signed prekey signature invalid.');
}

function x3dhIkm(parts: Uint8Array[]): Uint8Array {
  const ikm = new Uint8Array(32 + parts.reduce((n, p) => n + p.length, 0));
  ikm.set(F_PREFIX);
  let off = 32;
  for (const part of parts) { ikm.set(part, off); off += part.length; }
  return ikm;
}
const x3dhInfo = (matchId: string, a: string, b: string) => `chat-x3dh-v1|${matchId}|${a}|${b}`;

// ---------- KDFs ----------

export async function kdfRk(rk: Uint8Array, dhOut: Uint8Array, matchId: string, senderId: string, direction: 'send' | 'recv'): Promise<[Uint8Array, Uint8Array]> {
  const out = await hkdfBytes(dhOut, rk, `chat-rk-v1|${matchId}|${senderId}|${direction}`, 64);
  return [out.slice(0, 32), out.slice(32, 64)];
}

export async function kdfCk(ck: Uint8Array, matchId: string, senderId: string, direction: 'send' | 'recv'): Promise<[Uint8Array, Uint8Array]> {
  const zeroSalt = new Uint8Array(32);
  const mk = await hkdfBytes(ck, zeroSalt, `chat-mk-v1|${matchId}|${senderId}|${direction}|0x01`);
  const next = await hkdfBytes(ck, zeroSalt, `chat-ck-v1|${matchId}|${senderId}|${direction}|0x02`);
  return [mk, next];
}

async function aesKey(raw: Uint8Array): Promise<CryptoKey> {
  return crypto.subtle.importKey('raw', raw as BufferSource, { name: 'AES-GCM' }, false, ['encrypt', 'decrypt']);
}

// ---------- X3DH ----------

export async function x3dhInitiate(args: {
  matchId: string;
  meId: string;
  partnerId: string;
  myIdentityPriv: CryptoKey;
  partnerBundle: PrekeyBundle;
  partnerSigningPubB64: string;
  oneTimeIndex?: number;
}): Promise<{ state: RatchetState; header: RatchetHeader; sharedSecretHex: string }> {
  const bundle = args.partnerBundle;
  await verifySpk(bundle, args.partnerSigningPubB64);
  const eph = await x25519Pair();
  const opk = args.oneTimeIndex !== undefined ? bundle.oneTimePrekeys[args.oneTimeIndex] : undefined;
  const parts = [
    await dh(args.myIdentityPriv, bundle.signedPrekeyPublicKey),
    await dh(eph.privateKey, bundle.identityPublicKey),
    await dh(eph.privateKey, bundle.signedPrekeyPublicKey),
  ];
  if (opk) parts.push(await dh(eph.privateKey, opk.publicKey));
  const sk = await hkdfBytes(x3dhIkm(parts), enc.encode(args.matchId), x3dhInfo(args.matchId, args.meId, args.partnerId));

  const dhPair = await x25519Pair();
  const dhOut = await dh(dhPair.privateKey, bundle.signedPrekeyPublicKey);
  const [rk, cks] = await kdfRk(sk, dhOut, args.matchId, args.meId, 'send');
  const state: RatchetState = {
    matchId: args.matchId,
    me: args.meId,
    partner: args.partnerId,
    rk: b64encode(rk),
    cks: b64encode(cks),
    dhsPrivJwk: await crypto.subtle.exportKey('jwk', dhPair.privateKey),
    dhsPubB64: b64encode(await rawPub(dhPair.publicKey)),
    ns: 0,
    nr: 0,
    pn: 0,
    skipped: {},
    opkId: opk?.id,
    reduced: !opk,
  };
  return {
    state,
    header: {
      dhPub: state.dhsPubB64!,
      pn: 0,
      n: 0,
      opkId: opk?.id,
      ephPub: b64encode(await rawPub(eph.publicKey)),
    },
    sharedSecretHex: hexOf(sk),
  };
}

export async function x3dhRespond(args: {
  matchId: string;
  meId: string;
  partnerId: string;
  myIdentityPriv: CryptoKey;
  mySignedPrekeyPrivJwk: JsonWebKey;
  myOneTimePrivJwks: Record<number, JsonWebKey> | JsonWebKey[];
  header: RatchetHeader;
  theirIdentityPubB64: string;
}): Promise<{ state: RatchetState; sharedSecretHex: string }> {
  if (!args.header.ephPub) throw new Error('First-message header missing X3DH ephemeral.');
  const spkPriv = await crypto.subtle.importKey('jwk', args.mySignedPrekeyPrivJwk, { name: 'X25519' }, false, ['deriveBits']);
  const parts = [
    await dh(spkPriv, args.theirIdentityPubB64),
    await dh(args.myIdentityPriv, args.header.ephPub),
    await dh(spkPriv, args.header.ephPub),
  ];
  let reduced = true;
  if (args.header.opkId !== undefined) {
    const byId = args.myOneTimePrivJwks as Record<number, JsonWebKey>;
    const opkPriv = Array.isArray(args.myOneTimePrivJwks)
      ? args.myOneTimePrivJwks[args.header.opkId]
      : byId[args.header.opkId];
    if (!opkPriv) throw new Error('Unknown one-time prekey.');
    const key = await crypto.subtle.importKey('jwk', opkPriv, { name: 'X25519' }, false, ['deriveBits']);
    parts.push(await dh(key, args.header.ephPub));
    reduced = false;
  }
  const sk = await hkdfBytes(x3dhIkm(parts), enc.encode(args.matchId), x3dhInfo(args.matchId, args.partnerId, args.meId));

  // Receiving chain from SK using the initiator's first ratchet pub:
  // DH_out = DH(initiatorRatchetPriv, mySPKpub) re-derived here as
  // DH(mySPKpriv, initiatorRatchetPub) — same shared secret.
  const dhOut = await dh(spkPriv, args.header.dhPub);
  const [rk, ckr] = await kdfRk(sk, dhOut, args.matchId, args.partnerId, 'send');
  // Responder also generates its first DH pair and derives its sending
  // chain immediately (standard initialization): DH(newPriv, initiator
  // ratchet pub) with the next RK step. This lets B reply before any
  // further ratchet step and mirrors the initiator's derivation.
  const dhPair = await x25519Pair();
  const dhOut2 = await dh(dhPair.privateKey, args.header.dhPub);
  const [rk2, cks] = await kdfRk(rk, dhOut2, args.matchId, args.meId, 'send');
  const state: RatchetState = {
    matchId: args.matchId,
    me: args.meId,
    partner: args.partnerId,
    rk: b64encode(rk2),
    ckr: b64encode(ckr),
    cks: b64encode(cks),
    dhsPrivJwk: await crypto.subtle.exportKey('jwk', dhPair.privateKey),
    dhsPubB64: b64encode(await rawPub(dhPair.publicKey)),
    dhrPubB64: args.header.dhPub,
    ns: 0,
    nr: 0,
    pn: 0,
    skipped: {},
    reduced,
  };
  return { state, sharedSecretHex: hexOf(sk) };
}

// ---------- seal / open ----------

// Clone-commit wrappers (#92): work on a deep copy and only publish the
// mutated state back onto the caller's object after success, so a failed
// open/seal (e.g. forged header) cannot destroy keys or desync the chain.
export async function ratchetSeal(state: RatchetState, textBytes: Uint8Array): Promise<{ ciphertext: Uint8Array; nonce: Uint8Array; header: RatchetHeader }> {
  const working = structuredClone(state);
  const sealed = await ratchetSealInner(working, textBytes);
  Object.assign(state, working);
  return sealed;
}

async function ratchetSealInner(state: RatchetState, textBytes: Uint8Array): Promise<{ ciphertext: Uint8Array; nonce: Uint8Array; header: RatchetHeader }> {
  if (!state.cks || !state.dhsPubB64) throw new Error('No sending chain. Establish first.');
  const [mk, nextCk] = await kdfCk(b64decode(state.cks), state.matchId, state.me, 'send');
  state.cks = b64encode(nextCk);
  const header: RatchetHeader = { dhPub: state.dhsPubB64, pn: state.pn, n: state.ns, opkId: state.opkId };
  const nonce = crypto.getRandomValues(new Uint8Array(12));
  const key = await aesKey(mk);
  const sealed = await crypto.subtle.encrypt({ name: 'AES-GCM', iv: nonce as BufferSource }, key, textBytes as BufferSource);
  state.ns += 1;
  // NOTE (#93): opkId is intentionally retained until the session is
  // replaced — clearing it at seal time made failed-POST retries seal
  // without the OPK, diverging from the responder's X3DH secret.
  return { ciphertext: new Uint8Array(sealed), nonce, header };
}

export async function ratchetOpen(state: RatchetState, header: RatchetHeader, ciphertext: Uint8Array, nonce: Uint8Array): Promise<Uint8Array> {
  const working = structuredClone(state);
  const opened = await ratchetOpenInner(working, header, ciphertext, nonce);
  Object.assign(state, working);
  return opened;
}

async function ratchetOpenInner(state: RatchetState, header: RatchetHeader, ciphertext: Uint8Array, nonce: Uint8Array): Promise<Uint8Array> {
  const skippedId = `${header.dhPub}:${header.n}`;
  const skipped = state.skipped[skippedId];
  if (skipped) {
    delete state.skipped[skippedId];
    const key = await aesKey(b64decode(skipped));
    return new Uint8Array(await crypto.subtle.decrypt({ name: 'AES-GCM', iv: nonce as BufferSource }, key, ciphertext as BufferSource));
  }
  if (header.dhPub !== state.dhrPubB64) {
    await skipReceiving(state, state.dhrPubB64 ? header.pn : 0);
    await dhRatchetReceive(state, header.dhPub);
  }
  await skipReceiving(state, header.n);
  if (!state.ckr) throw new Error('No receiving chain.');
  const [mk, nextCk] = await kdfCk(b64decode(state.ckr), state.matchId, state.partner, 'send');
  state.ckr = b64encode(nextCk);
  state.nr += 1;
  const key = await aesKey(mk);
  return new Uint8Array(await crypto.subtle.decrypt({ name: 'AES-GCM', iv: nonce as BufferSource }, key, ciphertext as BufferSource));
}

const MAX_SKIP_JUMP = 1000;

async function skipReceiving(state: RatchetState, until: number): Promise<void> {
  if (until - state.nr > MAX_SKIP_JUMP) {
    throw new Error('Message number jump too large; refusing to skip ahead.');
  }
  if (!state.ckr) {
    if (until === 0) return;
    throw new Error('Receiving chain not established yet.');
  }
  while (state.nr < until) {
    const [mk, nextCk] = await kdfCk(b64decode(state.ckr), state.matchId, state.partner, 'send');
    state.skipped[`${state.dhrPubB64}:${state.nr}`] = b64encode(mk);
    const keys = Object.keys(state.skipped);
    while (keys.length > MAX_SKIPPED) delete state.skipped[keys.shift()!];
    state.ckr = b64encode(nextCk);
    state.nr += 1;
  }
}

async function dhRatchetReceive(state: RatchetState, newDHrPub: string): Promise<void> {
  if (!state.dhsPrivJwk) throw new Error('No sending keypair to ratchet with.');
  state.pn = state.ns;
  state.ns = 0;
  state.dhrPubB64 = newDHrPub;
  state.nr = 0;
  const priv = await crypto.subtle.importKey('jwk', state.dhsPrivJwk, { name: 'X25519' }, false, ['deriveBits']);
  const dhOut = await dh(priv, newDHrPub);
  const [rk, ckr] = await kdfRk(b64decode(state.rk), dhOut, state.matchId, state.partner, 'send');
  state.rk = b64encode(rk);
  state.ckr = b64encode(ckr);
  const pair = await x25519Pair();
  state.dhsPrivJwk = await crypto.subtle.exportKey('jwk', pair.privateKey);
  state.dhsPubB64 = b64encode(await rawPub(pair.publicKey));
  const dhOut2 = await dh(pair.privateKey, newDHrPub);
  const [rk2, cks] = await kdfRk(b64decode(state.rk), dhOut2, state.matchId, state.me, 'send');
  state.rk = b64encode(rk2);
  state.cks = b64encode(cks);
  state.ns = 0;
}
