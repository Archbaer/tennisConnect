// End-to-end encrypted 1:1 chat crypto (browser-local only).
//
// Identity: X25519 encryption keypair + Ed25519 signing keypair, generated
// in WebCrypto. The private keys never leave this device unencrypted: they
// are exported once as JWK, wrapped with AES-GCM under a key derived from
// the user's safeword (PBKDF2-HMAC-SHA256, 600k iterations), stored in
// IndexedDB, and optionally exported as a backup file for other devices.
//
// Messages: conversation secret = HKDF over X25519 ECDH with the match id.
// Per-direction keys are HKDF(secret, "chat-send"/"chat-recv" + counter).
// Plaintexts are padded to fixed size buckets before AES-GCM sealing so
// ciphertext length leaks at most a bucket. Franking: the sender signs
// SHA-256(ciphertext) || matchId || senderId || seq || clientTs with their
// Ed25519 identity key; the server stores that signature so a moderator
// can later verify a reported message cryptographically.

export type ChatIdentity = {
  encryptionPublicKey: string; // base64url raw
  signingPublicKey: string; // base64url raw
  fingerprint: string; // hex sha256(encPub || signPub)
};

export type UnlockedIdentity = {
  identity: ChatIdentity;
  encryptionPrivate: CryptoKey;
  signingPrivate: CryptoKey;
  // Private seed for local-history derivation (never persisted unlocked,
  // never sent anywhere). Derived from the private JWKs at unlock time.
  historySeed: string;
};

const DB_NAME = 'tennis-connect-chat';
const DB_VERSION = 1;
const STORE_KEYS = 'identity';
const STORE_HISTORY = 'history';
const PBKDF2_ITERATIONS = 600_000;
const PADDING_BUCKETS = [256, 512, 1024, 2048, 4096, 8192, 16384];

export function isChatCryptoSupported(): boolean {
  const subtle = globalThis.crypto?.subtle;
  if (!subtle || typeof globalThis.indexedDB === 'undefined') return false;
  return typeof subtle.generateKey === 'function'
    && typeof subtle.deriveBits === 'function'
    && 'importKey' in subtle;
}

export function b64encode(bytes: Uint8Array): string {
  let binary = '';
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary).replaceAll('+', '-').replaceAll('/', '_').replace(/=+$/, '');
}

export function b64decode(value: string): Uint8Array {
  const padded = value.replaceAll('-', '+').replaceAll('_', '/');
  const binary = atob(padded + '='.repeat((4 - (padded.length % 4)) % 4));
  return Uint8Array.from(binary, (char) => char.charCodeAt(0));
}

function hex(bytes: Uint8Array): string {
  return [...bytes].map((byte) => byte.toString(16).padStart(2, '0')).join('');
}

async function sha256(data: Uint8Array): Promise<Uint8Array> {
  return new Uint8Array(await crypto.subtle.digest('SHA-256', data as BufferSource));
}

export async function fingerprintOf(encryptionPub: Uint8Array, signingPub: Uint8Array): Promise<string> {
  const joined = new Uint8Array(encryptionPub.length + signingPub.length);
  joined.set(encryptionPub);
  joined.set(signingPub, encryptionPub.length);
  return hex(await sha256(joined));
}

async function deriveWrapKey(secret: string, salt: Uint8Array): Promise<CryptoKey> {
  const material = await crypto.subtle.importKey('raw', new TextEncoder().encode(secret), 'PBKDF2', false, ['deriveKey']);
  return crypto.subtle.deriveKey(
    { name: 'PBKDF2', salt: salt as BufferSource, iterations: PBKDF2_ITERATIONS, hash: 'SHA-256' },
    material,
    { name: 'AES-GCM', length: 256 },
    false,
    ['encrypt', 'decrypt'],
  );
}

async function wrapPrivateKeys(secret: string, salt: Uint8Array, payload: unknown): Promise<Uint8Array> {
  const key = await deriveWrapKey(secret, salt);
  const nonce = crypto.getRandomValues(new Uint8Array(12));
  const sealed = await crypto.subtle.encrypt(
    { name: 'AES-GCM', iv: nonce as BufferSource },
    key,
    new TextEncoder().encode(JSON.stringify(payload)),
  );
  const out = new Uint8Array(nonce.length + sealed.byteLength);
  out.set(nonce);
  out.set(new Uint8Array(sealed), nonce.length);
  return out;
}

async function unwrapPrivateKeys<T>(secret: string, salt: Uint8Array, blob: Uint8Array): Promise<T> {
  const key = await deriveWrapKey(secret, salt);
  const opened = await crypto.subtle.decrypt(
    { name: 'AES-GCM', iv: blob.slice(0, 12) as BufferSource },
    key,
    blob.slice(12) as BufferSource,
  );
  return JSON.parse(new TextDecoder().decode(opened)) as T;
}

type StoredIdentity = {
  wrapped: string; // base64url(nonce || ciphertext)
  salt: string; // base64url
  identity: ChatIdentity;
};

// createIdentity generates a keypair, wraps the private keys under the
// safeword, persists the wrapped blob locally, and returns the public
// identity for publishing. Also generates a one-time recovery code.
export async function createIdentity(safeword: string): Promise<{
  identity: ChatIdentity;
  recoveryCode: string;
  recoverySalt: Uint8Array;
  recoveryWrapped: Uint8Array;
  wrapped: Uint8Array;
  salt: Uint8Array;
}> {
  const encPair = (await crypto.subtle.generateKey({ name: 'X25519' }, true, ['deriveBits'])) as CryptoKeyPair;
  const signPair = (await crypto.subtle.generateKey({ name: 'Ed25519' }, true, ['sign', 'verify'])) as CryptoKeyPair;
  const [encPub, signPub] = await Promise.all([
    crypto.subtle.exportKey('raw', encPair.publicKey),
    crypto.subtle.exportKey('raw', signPair.publicKey),
  ]);
  const identity: ChatIdentity = {
    encryptionPublicKey: b64encode(new Uint8Array(encPub)),
    signingPublicKey: b64encode(new Uint8Array(signPub)),
    fingerprint: await fingerprintOf(new Uint8Array(encPub), new Uint8Array(signPub)),
  };
  const payload = {
    encryptionPrivateJwk: await crypto.subtle.exportKey('jwk', encPair.privateKey),
    signingPrivateJwk: await crypto.subtle.exportKey('jwk', signPair.privateKey),
  };
  const salt = crypto.getRandomValues(new Uint8Array(16));
  const wrapped = await wrapPrivateKeys(safeword, salt, payload);
  // Deliberately NOT persisted yet: the caller publishes the identity and
  // uploads the recovery blob first, then calls persistIdentity(). A
  // failed setup must not leave an orphan local identity behind (#43).

  const recoveryCode = b64encode(crypto.getRandomValues(new Uint8Array(16)));
  const recoverySalt = crypto.getRandomValues(new Uint8Array(16));
  const recoveryWrapped = await wrapPrivateKeys(recoveryCode, recoverySalt, payload);
  return { identity, recoveryCode, recoverySalt, recoveryWrapped, wrapped, salt };
}

// persistIdentity stores a previously generated wrapped identity locally.
// Call ONLY after the server has accepted the public identity and the
// recovery blob (see createIdentity).
export async function persistIdentity(wrapped: Uint8Array, salt: Uint8Array, identity: ChatIdentity): Promise<void> {
  await idbPut(STORE_KEYS, 'me', { wrapped: b64encode(wrapped), salt: b64encode(salt), identity } satisfies StoredIdentity);
}

// clearLocalIdentity removes any local identity (orphan cleanup when the
// server has no matching identity for this device).
export async function clearLocalIdentity(): Promise<void> {
  const db = await openDb();
  await new Promise<void>((resolve, reject) => {
    const tx = db.transaction(STORE_KEYS, 'readwrite');
    tx.objectStore(STORE_KEYS).delete('me');
    tx.oncomplete = () => resolve();
    tx.onerror = () => reject(tx.error);
  });
}

async function importUnlocked(payload: {
  encryptionPrivateJwk: JsonWebKey;
  signingPrivateJwk: JsonWebKey;
}, identity: ChatIdentity): Promise<UnlockedIdentity> {
  const [encryptionPrivate, signingPrivate] = await Promise.all([
    crypto.subtle.importKey('jwk', payload.encryptionPrivateJwk, { name: 'X25519' }, false, ['deriveBits']),
    crypto.subtle.importKey('jwk', payload.signingPrivateJwk, { name: 'Ed25519' }, false, ['sign']),
  ]);
  const historySeed = `${identity.fingerprint}:${payload.encryptionPrivateJwk.d ?? ''}:${payload.signingPrivateJwk.d ?? ''}`;
  return { identity, encryptionPrivate, signingPrivate, historySeed };
}

// buildUnlocked constructs an in-memory identity from fresh keypairs
// WITHOUT touching IndexedDB (used by tests and two-party simulations).
export async function buildUnlocked(): Promise<UnlockedIdentity> {
  const encPair = (await crypto.subtle.generateKey({ name: 'X25519' }, true, ['deriveBits'])) as CryptoKeyPair;
  const signPair = (await crypto.subtle.generateKey({ name: 'Ed25519' }, true, ['sign', 'verify'])) as CryptoKeyPair;
  const [encPub, signPub] = await Promise.all([
    crypto.subtle.exportKey('raw', encPair.publicKey),
    crypto.subtle.exportKey('raw', signPair.publicKey),
  ]);
  const identity: ChatIdentity = {
    encryptionPublicKey: b64encode(new Uint8Array(encPub)),
    signingPublicKey: b64encode(new Uint8Array(signPub)),
    fingerprint: await fingerprintOf(new Uint8Array(encPub), new Uint8Array(signPub)),
  };
  return importUnlocked({
    encryptionPrivateJwk: await crypto.subtle.exportKey('jwk', encPair.privateKey),
    signingPrivateJwk: await crypto.subtle.exportKey('jwk', signPair.privateKey),
  }, identity);
}

// unlockIdentity unwraps the locally stored keys with the safeword.
// Throws on wrong safeword (AES-GCM tag mismatch).
export async function unlockIdentity(safeword: string): Promise<UnlockedIdentity> {
  const stored = (await idbGet(STORE_KEYS, 'me')) as StoredIdentity | undefined;
  if (!stored) throw new Error('No chat identity on this device yet.');
  const payload = await unwrapPrivateKeys<{ encryptionPrivateJwk: JsonWebKey; signingPrivateJwk: JsonWebKey }>(
    safeword, b64decode(stored.salt), b64decode(stored.wrapped),
  );
  return importUnlocked(payload, stored.identity);
}

// unlockWithRecovery unwraps keys with a one-time recovery code against a
// server-stored recovery blob (wrapped key + salt), then persists locally.
export async function unlockWithRecovery(
  recoveryCode: string,
  wrappedB64: string,
  saltB64: string,
  identity: ChatIdentity,
  newSafeword: string,
): Promise<UnlockedIdentity> {
  const payload = await unwrapPrivateKeys<{ encryptionPrivateJwk: JsonWebKey; signingPrivateJwk: JsonWebKey }>(
    recoveryCode, b64decode(saltB64), b64decode(wrappedB64),
  );
  // Re-wrap under the user's safeword so the recovered device unlocks with
  // the safeword afterwards; the recovery code stays a one-time bootstrap
  // secret and never becomes the permanent local unlock secret (#48).
  const salt = crypto.getRandomValues(new Uint8Array(16));
  const wrapped = await wrapPrivateKeys(newSafeword, salt, payload);
  await idbPut(STORE_KEYS, 'me', { wrapped: b64encode(wrapped), salt: b64encode(salt), identity } satisfies StoredIdentity);
  return importUnlocked(payload, identity);
}

// exportBackup produces a portable wrapped-identity file for transfer to
// another device (still safeword-encrypted).
export async function exportBackup(safeword: string): Promise<string> {
  const stored = (await idbGet(STORE_KEYS, 'me')) as StoredIdentity | undefined;
  if (!stored) throw new Error('No chat identity on this device yet.');
  const payload = await unwrapPrivateKeys<unknown>(safeword, b64decode(stored.salt), b64decode(stored.wrapped));
  const salt = crypto.getRandomValues(new Uint8Array(16));
  const wrapped = await wrapPrivateKeys(safeword, salt, payload);
  return JSON.stringify({ v: 1, wrapped: b64encode(wrapped), salt: b64encode(salt), identity: stored.identity });
}

export async function importBackup(backupJson: string, safeword: string): Promise<UnlockedIdentity> {
  const parsed = JSON.parse(backupJson) as StoredIdentity;
  const payload = await unwrapPrivateKeys<{ encryptionPrivateJwk: JsonWebKey; signingPrivateJwk: JsonWebKey }>(
    safeword, b64decode(parsed.salt), b64decode(parsed.wrapped),
  );
  await idbPut(STORE_KEYS, 'me', parsed);
  return importUnlocked(payload, parsed.identity);
}

export async function hasLocalIdentity(): Promise<boolean> {
  return (await idbGet(STORE_KEYS, 'me')) !== undefined;
}

export async function localFingerprint(): Promise<string | null> {
  const stored = (await idbGet(STORE_KEYS, 'me')) as StoredIdentity | undefined;
  return stored?.identity.fingerprint ?? null;
}

// Conversation secret (raw bytes) from ECDH with the partner's public key.
// Returned as bytes: it is HKDF input key material for per-message keys,
// never used directly as a cipher key.
async function conversationSecret(
  unlocked: UnlockedIdentity,
  partnerEncryptionPublicKeyB64: string,
  matchId: string,
): Promise<Uint8Array> {
  const partnerPub = await crypto.subtle.importKey(
    'raw', b64decode(partnerEncryptionPublicKeyB64) as BufferSource, { name: 'X25519' }, false, [],
  );
  const shared = await crypto.subtle.deriveBits(
    { name: 'X25519', public: partnerPub }, unlocked.encryptionPrivate, 256,
  );
  const material = await crypto.subtle.importKey('raw', new Uint8Array(shared), 'HKDF', false, ['deriveBits']);
  const derived = await crypto.subtle.deriveBits(
    { name: 'HKDF', hash: 'SHA-256', salt: new TextEncoder().encode(matchId), info: new TextEncoder().encode('chat-conversation-v1') },
    material,
    256,
  );
  return new Uint8Array(derived);
}

// Both parties derive the SAME per-message key from the shared secret and
// sequence number. (Sender/recipient direction labels would derive
// different keys and make every message undecryptable.)
async function messageKey(secret: Uint8Array, counter: number): Promise<CryptoKey> {
  const info = new TextEncoder().encode(`chat-msg-${counter}`);
  const material = await crypto.subtle.importKey('raw', secret as BufferSource, 'HKDF', false, ['deriveKey']);
  return crypto.subtle.deriveKey(
    { name: 'HKDF', hash: 'SHA-256', salt: new Uint8Array(0), info: info as BufferSource },
    material,
    { name: 'AES-GCM', length: 256 },
    false,
    ['encrypt', 'decrypt'],
  );
}

// padToBucket pads with PKCS#7-like byte runs to the next fixed bucket so
// ciphertext length reveals at most the bucket. Format: [len:2 BE][text][pad...]
export function padEnvelope(text: string): Uint8Array {
  const body = new TextEncoder().encode(text);
  const total = body.length + 2;
  const bucket = PADDING_BUCKETS.find((size) => size >= total) ?? 16384;
  if (bucket < total) throw new Error('Message too long.');
  const out = new Uint8Array(bucket);
  out[0] = (body.length >> 8) & 0xff;
  out[1] = body.length & 0xff;
  out.set(body, 2);
  out.fill(0x2e, 2 + body.length);
  return out;
}

export function unpadEnvelope(bytes: Uint8Array): string {
  if (bytes.length < 2) return '';
  const length = (bytes[0] << 8) | bytes[1];
  if (length === 0 || 2 + length > bytes.length) return new TextDecoder().decode(bytes);
  return new TextDecoder().decode(bytes.slice(2, 2 + length));
}

// Franking payload is built internally by sealMessage/verifyFranking:
// SHA-256(ciphertext) || "|" || matchId || "|" || senderId || "|" || seq
// || "|" || clientTs, signed with the sender's Ed25519 identity key.

export async function sealMessage(args: {
  unlocked: UnlockedIdentity;
  partnerEncryptionPublicKey: string;
  matchId: string;
  senderId: string;
  seq: number;
  text: string;
}): Promise<{ ciphertext: Uint8Array; nonce: Uint8Array; frankSig: Uint8Array; clientTs: string }> {
  const secret = await conversationSecret(args.unlocked, args.partnerEncryptionPublicKey, args.matchId);
  const key = await messageKey(secret, args.seq);
  const nonce = crypto.getRandomValues(new Uint8Array(12));
  const sealed = await crypto.subtle.encrypt(
    { name: 'AES-GCM', iv: nonce as BufferSource },
    key,
    padEnvelope(args.text) as BufferSource,
  );
  const ciphertext = new Uint8Array(sealed);
  const clientTs = new Date().toISOString();
  const hash = await sha256(ciphertext);
  const payload = frankPayload(args.matchId, args.senderId, args.seq, clientTs, hash);
  const sig = new Uint8Array(await crypto.subtle.sign('Ed25519', args.unlocked.signingPrivate, payload as BufferSource));
  return { ciphertext, nonce, frankSig: sig, clientTs };
}

export async function openMessage(args: {
  unlocked: UnlockedIdentity;
  partnerEncryptionPublicKey: string;
  matchId: string;
  seq: number;
  ciphertext: Uint8Array;
  nonce: Uint8Array;
}): Promise<string> {
  const secret = await conversationSecret(args.unlocked, args.partnerEncryptionPublicKey, args.matchId);
  const key = await messageKey(secret, args.seq);
  const opened = await crypto.subtle.decrypt(
    { name: 'AES-GCM', iv: args.nonce as BufferSource },
    key,
    args.ciphertext as BufferSource,
  );
  return unpadEnvelope(new Uint8Array(opened));
}

function frankPayload(
  matchId: string,
  senderId: string,
  seq: number,
  clientTs: string,
  ciphertextHash: Uint8Array,
): Uint8Array {
  const tail = new TextEncoder().encode(`|${matchId}|${senderId}|${seq}|${clientTs}`);
  const out = new Uint8Array(ciphertextHash.length + tail.length);
  out.set(ciphertextHash);
  out.set(tail, ciphertextHash.length);
  return out;
}

// Verify a franking signature (moderator-side verification helper).
export async function verifyFranking(args: {
  signingPublicKeyB64: string;
  matchId: string;
  senderId: string;
  seq: number;
  clientTs: string;
  ciphertext: Uint8Array;
  signature: Uint8Array;
}): Promise<boolean> {
  const pub = await crypto.subtle.importKey(
    'raw', b64decode(args.signingPublicKeyB64) as BufferSource, { name: 'Ed25519' }, false, ['verify'],
  );
  const hash = await sha256(args.ciphertext);
  return crypto.subtle.verify(
    'Ed25519',
    pub,
    args.signature as BufferSource,
    frankPayload(args.matchId, args.senderId, args.seq, args.clientTs, hash) as BufferSource,
  );
}

// ---- local history (encrypted at rest in IndexedDB) ----

export type LocalMessage = {
  matchId: string;
  seq: number;
  senderId: string;
  text: string;
  clientTs: string;
};

export async function storeLocalMessage(unlocked: UnlockedIdentity, message: LocalMessage): Promise<void> {
  const key = await deriveHistoryKey(unlocked);
  const nonce = crypto.getRandomValues(new Uint8Array(12));
  const sealed = await crypto.subtle.encrypt(
    { name: 'AES-GCM', iv: nonce as BufferSource },
    key,
    new TextEncoder().encode(JSON.stringify(message)),
  );
  await idbPut(STORE_HISTORY, `${message.matchId}:${message.senderId}:${message.seq}`, {
    nonce: b64encode(nonce),
    data: b64encode(new Uint8Array(sealed)),
  });
}

async function deriveHistoryKey(unlocked: UnlockedIdentity): Promise<CryptoKey> {
  // Derived from PRIVATE key material (historySeed, set at unlock time).
  // Never derive from public key material: anyone could recompute it.
  const seed = unlocked.historySeed;
  if (!seed) throw new Error('Chat identity is locked.');
  const material = await crypto.subtle.importKey(
    'raw',
    new TextEncoder().encode(seed),
    'HKDF',
    false,
    ['deriveKey'],
  );
  return crypto.subtle.deriveKey(
    { name: 'HKDF', hash: 'SHA-256', salt: new Uint8Array(0), info: new TextEncoder().encode('chat-history-v1') as BufferSource },
    material,
    { name: 'AES-GCM', length: 256 },
    false,
    ['encrypt', 'decrypt'],
  );
}

export async function loadLocalHistory(unlocked: UnlockedIdentity, matchId: string): Promise<LocalMessage[]> {
  const key = await deriveHistoryKey(unlocked);
  const all = await idbAll(STORE_HISTORY);
  const messages: LocalMessage[] = [];
  for (const [recordKey, value] of Object.entries(all)) {
    if (!recordKey.startsWith(`${matchId}:`)) continue;
    const { nonce, data } = value as { nonce: string; data: string };
    try {
      const opened = await crypto.subtle.decrypt(
        { name: 'AES-GCM', iv: b64decode(nonce) as BufferSource },
        key,
        b64decode(data) as BufferSource,
      );
      messages.push(JSON.parse(new TextDecoder().decode(opened)) as LocalMessage);
    } catch {
      // Corrupt/foreign record: skip.
    }
  }
  return messages.sort((a, b) => a.seq - b.seq);
}

export async function requestPersistentStorage(): Promise<boolean> {
  try {
    if (navigator.storage?.persist) return await navigator.storage.persist();
  } catch {
    // Unsupported: history still works, may be evicted under pressure.
  }
  return false;
}

// ---- minimal IndexedDB helpers (no dependencies) ----

function openDb(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const request = indexedDB.open(DB_NAME, DB_VERSION);
    request.onupgradeneeded = () => {
      const db = request.result;
      if (!db.objectStoreNames.contains(STORE_KEYS)) db.createObjectStore(STORE_KEYS);
      if (!db.objectStoreNames.contains(STORE_HISTORY)) db.createObjectStore(STORE_HISTORY);
    };
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

async function idbGet(store: string, key: string): Promise<unknown> {
  const db = await openDb();
  return new Promise((resolve, reject) => {
    const tx = db.transaction(store, 'readonly');
    const request = tx.objectStore(store).get(key);
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

async function idbPut(store: string, key: string, value: unknown): Promise<void> {
  const db = await openDb();
  return new Promise((resolve, reject) => {
    const tx = db.transaction(store, 'readwrite');
    tx.objectStore(store).put(value, key);
    tx.oncomplete = () => resolve();
    tx.onerror = () => reject(tx.error);
  });
}

async function idbAll(store: string): Promise<Record<string, unknown>> {
  const db = await openDb();
  return new Promise((resolve, reject) => {
    const tx = db.transaction(store, 'readonly');
    const request = tx.objectStore(store).getAll();
    const keysRequest = tx.objectStore(store).getAllKeys();
    request.onsuccess = () => {
      keysRequest.onsuccess = () => {
        const values = request.result as unknown[];
        const keys = keysRequest.result as string[];
        resolve(Object.fromEntries(keys.map((key, index) => [key, values[index]])));
      };
      keysRequest.onerror = () => reject(keysRequest.error);
    };
    request.onerror = () => reject(request.error);
  });
}
