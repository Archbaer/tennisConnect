<script lang="ts">
import Icon from '#lib/Icon.svelte';
  import { api, apiJSON, type ChatEnvelope, type ChatIdentity, type Match, type Profile } from '#lib/api';
  import {
    b64decode,
    b64encode,
    clearLocalIdentity,
    deleteSession,
    fingerprintOf,
    createIdentity,
    ensureBundle,
    establishInitiator,
    establishResponder,
    hasLocalIdentity,
    loadSession,
    openRatchet,
    persistIdentity,
    sealRatchet,
    signFrankV2,
    saveSession,
    isChatCryptoSupported,
    loadLocalHistory,
    localFingerprint,
    openMessage,
    requestPersistentStorage,
    sealMessage,
    storeLocalMessage,
    unlockIdentity,
    unlockWithRecovery,
    type LocalMessage,
    type RatchetState,
    type UnlockedIdentity
  } from '#lib/chatCrypto';
  import { showToast } from '#lib/toasts';

  export let match: Match;
  export let me: string; // current user id

  let profileChecked = false;
  let chatEnabled = false;
  let identityReady = false;
  let serverIdentityExists = false;
  let needsRecovery = false;
  let recoveryCodeInput = '';
  let newSafewordInput = '';
  let undecryptableCount = 0;
  let recoverySaved = false;
  let session: RatchetState | null = null;
  let reducedProtection = false;
  let unsupported = !isChatCryptoSupported();
  let safeword = '';
  let confirmingConsent = false;
  let consentAgreed = false;
  let recoveryCodeShown = '';
  let messages: LocalMessage[] = [];
  let remoteEnvelopes: ChatEnvelope[] = [];
  let draft = '';
  let busy = false;
  let error = '';
  let unlocked: UnlockedIdentity | null = null;
  let partnerIdentity: ChatIdentity | null = null;
  let identityChanged = false;
  let partnerKeyMismatch = false;
  let partnerComputedFingerprint = '';
  let mySeq = 0;
  const seenSeqs = new Set<number>();
  let pollTimer: ReturnType<typeof setInterval> | null = null;

  $: if (match && !profileChecked) void loadProfile();
  $: if (unlocked && match?.chat_state === 'active') startPolling();
  $: if (!unlocked || match?.chat_state !== 'active') stopPolling();

  function startPolling() {
    if (pollTimer) return;
    void pollRemote();
    pollTimer = setInterval(() => void pollRemote(), 15000);
  }

  function stopPolling() {
    if (pollTimer) {
      clearInterval(pollTimer);
      pollTimer = null;
    }
  }

  async function loadProfile() {
    profileChecked = true;
    try {
      const profile = await apiJSON<Profile>('/api/v1/profile');
      chatEnabled = Boolean(profile.chat_enabled);
      const own = await apiJSON<{ exists: boolean; fingerprint?: string }>('/api/v1/chat/identity/me').catch(() => null);
      serverIdentityExists = Boolean(own?.exists);
      identityReady = await hasLocalIdentity();
      const localFp = identityReady ? await localFingerprint() : null;
      if (identityReady && own && !own.exists) {
        // Possibly another account's identity on a shared browser (#67):
        // NEVER auto-destroy it. Only clear when this account previously
        // recorded the local fingerprint as its own pending setup.
        const pendingKey = `chat-pending-fp:${me || 'device'}`;
        const pending = localStorage.getItem(pendingKey);
        if (pending && localFp === pending) {
          await clearLocalIdentity();
          identityReady = false;
        } else {
          // Leave the foreign identity untouched; this account needs its
          // own setup/recovery on this device.
          needsRecovery = false;
          identityReady = false;
          error = 'A chat identity from a different account exists on this browser. Sign in with that account to use it, or set up your own below (this replaces it only after successful setup).';
        }
      } else if (identityReady && own?.exists && own.fingerprint && localFp !== own.fingerprint) {
        // Different device identity than the server's: needs recovery.
        needsRecovery = true;
      } else if (!identityReady && own?.exists) {
        needsRecovery = true;
      }
      if (match.chat_state === 'active') {
        await loadPartner();
      }
    } catch {
      // Panel stays in its fallback state.
    }
  }

  function acknowledgePartnerIdentity() {
    if (!partnerIdentity) return;
    // Acknowledgement trusts the locally computed fingerprint (#91):
    // the server-supplied string is never the source of truth.
    const trusted = partnerComputedFingerprint || partnerIdentity.fingerprint;
    localStorage.setItem(`chat-fp-${match.match_id}`, trusted);
    localStorage.setItem(`chat-fp-ack-${match.match_id}`, trusted);
    identityChanged = false;
    partnerKeyMismatch = false;
  }

  async function loadPartner() {
    try {
      partnerIdentity = await apiJSON<ChatIdentity>(`/api/v1/chat/identity/${match.player_id}`);
      // Recompute the fingerprint from the key material itself (#91):
      // the server-supplied fingerprint string is never trusted — a
      // substituted key with a matching server string must mismatch.
      partnerComputedFingerprint = await fingerprintOf(
        b64decode(partnerIdentity.encryption_public_key),
        b64decode(partnerIdentity.signing_public_key)
      );
      partnerKeyMismatch =
        !!partnerIdentity.fingerprint && partnerIdentity.fingerprint !== partnerComputedFingerprint;
      const stored = localStorage.getItem(`chat-fp-ack-${match.match_id}`);
      const baseline = localStorage.getItem(`chat-fp-${match.match_id}`);
      if (baseline && partnerComputedFingerprint !== baseline) {
        // Changed since first seen and not yet acknowledged: warn on every
        // visit until the user explicitly acknowledges below (#67).
        identityChanged = stored !== partnerComputedFingerprint;
      } else if (!baseline) {
        localStorage.setItem(`chat-fp-${match.match_id}`, partnerComputedFingerprint);
      }
    } catch {
      partnerIdentity = null;
    }
  }

  async function agreeConsent() {
    await apiJSON('/api/v1/chat/consent', { method: 'POST', body: JSON.stringify({ version: 'chat-v1' }) });
    consentAgreed = true;
  }

  async function setupIdentity() {
    error = '';
    busy = true;
    try {
      // Always record consent: ticking the checkbox is the user's
      // agreement, not proof a receipt exists yet (#42).
      await agreeConsent();
      const words = safeword.trim().split(/\s+/).filter(Boolean);
      if (words.length < 4) {
        error = 'Choose a safeword of at least 4 words. You will need it on every device.';
        return;
      }
      const created = await createIdentity(safeword.trim());
      localStorage.setItem(`chat-pending-fp:${me || 'device'}`, created.identity.fingerprint);
      recoveryCodeShown = created.recoveryCode;
      await apiJSON('/api/v1/chat/identity', {
        method: 'POST',
        body: JSON.stringify({
          encryption_public_key: created.identity.encryptionPublicKey,
          signing_public_key: created.identity.signingPublicKey
        })
      });
      await apiJSON('/api/v1/chat/recovery', {
        method: 'PUT',
        body: JSON.stringify({
          wrapped_key_b64: b64encode(created.recoveryWrapped),
          salt_b64: b64encode(created.recoverySalt)
        })
      });
      // Persist locally only now that the server accepted everything (#43).
      await persistIdentity(created.wrapped, created.salt, created.identity);
      localStorage.removeItem(`chat-pending-fp:${me || 'device'}`);
      await requestPersistentStorage();
      identityReady = true;
      unlocked = await unlockIdentity(safeword.trim());
      await publishBundle();
      chatEnabled = true;
      showToast('Chat set up on this device. Keep your recovery code safe.');
    } catch (problem) {
      error = problem instanceof Error ? problem.message : 'Chat setup failed.';
    } finally {
      busy = false;
      safeword = '';
    }
  }

  async function unlockNow() {
    error = '';
    try {
      unlocked = await unlockIdentity(safeword.trim());
      await publishBundle();
      await ensureSession();
      await refreshHistory();
      showToast('Chat unlocked.');
    } catch {
      error = identityReady
        ? 'That safeword does not unlock chat on this device.'
        : 'No chat identity on this device yet. Use recovery or set up chat below.';
    } finally {
      safeword = '';
    }
  }

  async function recoverNow() {
    error = '';
    try {
      const code = recoveryCodeInput.trim();
      const newSafeword = newSafewordInput.trim();
      if (!code) {
        error = 'Paste your recovery code first.';
        return;
      }
      if (newSafeword.split(/\s+/).filter(Boolean).length < 4) {
        error = 'Choose a new safeword of at least 4 words for this device.';
        return;
      }
      const recovery = await apiJSON<{ wrapped_key_b64: string; salt_b64: string }>('/api/v1/chat/recovery');
      const own = await apiJSON<ChatIdentity & { exists: boolean }>('/api/v1/chat/identity/me');
      if (!own.exists || !own.encryption_public_key) {
        error = 'No published chat identity to recover. Set up chat on your original device first.';
        return;
      }
      unlocked = await unlockWithRecovery(code, recovery.wrapped_key_b64, recovery.salt_b64, {
        encryptionPublicKey: own.encryption_public_key,
        signingPublicKey: own.signing_public_key,
        fingerprint: own.fingerprint
      }, newSafeword);
      needsRecovery = false;
      identityReady = true;
      await loadPartner();
      await refreshHistory();
      showToast('Chat recovered on this device.');
    } catch {
      error = 'Recovery code did not work. Check it and try again.';
    } finally {
      safeword = '';
    }
  }

  async function refreshHistory() {
    if (!unlocked) return;
    messages = await loadLocalHistory(unlocked, match.match_id);
    for (const message of messages) {
      if (message.senderId === me) mySeq = Math.max(mySeq, message.seq + 1);
      seenSeqs.add(message.seq);
    }
  }

  async function publishBundle() {
    if (!unlocked) return;
    try {
      await ensureBundle({
        unlocked,
        publish: async (bundle, oneTimePublicKeys) => {
          const response = await apiJSON<{ one_time_prekey_ids: number[] }>('/api/v1/chat/prekeys', {
            method: 'PUT',
            body: JSON.stringify({
              signed_prekey: {
                public_key: bundle.signedPrekeyPublicKey,
                signature: bundle.signedPrekeySignature
              },
              one_time_prekeys: oneTimePublicKeys
            })
          });
          return response.one_time_prekey_ids;
        }
      });
    } catch {
      // Bundle publish failure must not block unlock; sessions retry on send.
    }
  }

  async function ensureSession(): Promise<RatchetState | null> {
    if (!unlocked || match.chat_state !== 'active') return session;
    const loaded = await loadSession(unlocked, match.match_id);
    if (loaded) {
      session = loaded;
      reducedProtection = loaded.reduced;
      return session;
    }
    return session;
  }

  async function establishIfNeeded(firstEnvelope?: ChatEnvelope): Promise<RatchetState | null> {
    if (!unlocked) return null;
    if (session) return session;
    const loaded = await loadSession(unlocked, match.match_id);
    if (loaded) {
      session = loaded;
      reducedProtection = loaded.reduced;
      return session;
    }
    if (firstEnvelope?.header_dh_pub) {
      session = await establishResponder({
        unlocked,
        matchId: match.match_id,
        meId: me,
        partnerId: match.player_id,
        header: {
          dhPub: firstEnvelope.header_dh_pub,
          pn: firstEnvelope.header_pn ?? 0,
          n: firstEnvelope.seq,
          opkId: firstEnvelope.header_opk_id,
          ephPub: (firstEnvelope as { eph_pub?: string }).eph_pub
        },
        theirIdentityPubB64: partnerIdentity!.encryption_public_key
      });
      reducedProtection = session.reduced;
      await saveSession(unlocked, session);
      return session;
    }
    return null;
  }

  async function transition(action: 'request' | 'accept' | 'decline') {
    busy = true;
    error = '';
    try {
      await apiJSON(`/api/v1/matches/${match.match_id}/chat/${action}`, { method: 'POST' });
      match = {
        ...match,
        chat_state: action === 'accept' ? 'active' : action === 'decline' ? 'declined' : 'requested',
        chat_requested_by: action === 'request' ? me : match.chat_requested_by
      };
      if (match.chat_state === 'active') await loadPartner();
      showToast(action === 'request' ? 'Chat request sent.' : action === 'accept' ? 'Chat is on.' : 'Chat declined. Socials only.');
    } catch (problem) {
      error = problem instanceof Error ? problem.message : 'That did not work.';
    } finally {
      busy = false;
    }
  }

  let pollInFlight = false;

  async function pollRemote() {
    if (!unlocked || !partnerIdentity || match.chat_state !== 'active') return;
    // Coalesce concurrent polls (interval + manual click + unlock): two
    // overlapping establishment/decrypt passes raced on session state and
    // intermittently lost the first ratchet envelope in CI.
    if (pollInFlight) return;
    pollInFlight = true;
    try {
      await pollRemoteInner();
    } finally {
      pollInFlight = false;
    }
  }

  async function pollRemoteInner() {
    const currentUnlocked = unlocked;
    const currentPartner = partnerIdentity;
    if (!currentUnlocked || !currentPartner || partnerKeyMismatch) return;
    try {
      const page = await apiJSON<{ messages: ChatEnvelope[] }>(
        `/api/v1/chat/messages?match_id=${encodeURIComponent(match.match_id)}`
      );
      remoteEnvelopes = page.messages;
      const ackable: string[] = [];
      for (const envelope of remoteEnvelopes) {
        if (envelope.sender_id === me) {
          ackable.push(envelope.id);
          mySeq = Math.max(mySeq, envelope.seq + 1);
          continue;
        }
        const hadSession = session !== null;
        try {
          let text: string;
          if (envelope.header_dh_pub) {
            const st = await establishIfNeeded(envelope);
            if (!st) throw new Error('No ratchet session yet.');
            text = await openRatchet({
              unlocked: currentUnlocked,
              state: st,
              header: {
                dhPub: envelope.header_dh_pub,
                pn: envelope.header_pn ?? 0,
                n: envelope.header_n ?? envelope.seq,
                opkId: envelope.header_opk_id,
                ephPub: (envelope as { eph_pub?: string }).eph_pub
              },
              ciphertext: b64decode(envelope.ciphertext_b64),
              nonce: b64decode(envelope.nonce_b64)
            });
          } else {
            text = await openMessage({
              unlocked: currentUnlocked,
              partnerEncryptionPublicKey: currentPartner.encryption_public_key,
              matchId: match.match_id,
              seq: envelope.seq,
              ciphertext: b64decode(envelope.ciphertext_b64),
              nonce: b64decode(envelope.nonce_b64)
            });
          }
          ackable.push(envelope.id);
          const local: LocalMessage = {
            matchId: match.match_id,
            seq: envelope.seq,
            senderId: envelope.sender_id,
            text,
            clientTs: envelope.client_ts
          };
          await storeLocalMessage(currentUnlocked, local);
          // Replace any placeholder entry for this envelope (a prior
          // failed decrypt may have left one) instead of appending only.
          messages = [
            ...messages.filter((item) => !(item.seq === envelope.seq && item.senderId === envelope.sender_id)),
            local
          ].sort((a, b) => a.seq - b.seq);
        } catch {
          // Session freshly established for this envelope but decrypt
          // failed: discard it (memory + storage) so the next poll
          // re-establishes cleanly instead of retrying poisoned state.
          if (!hadSession && session) {
            session = null;
            await deleteSession(match.match_id).catch(() => undefined);
          }
          // Undecryptable envelope: do NOT ack it (message must survive for
          // retry after a fix/re-key, #51). Show a placeholder only.
          undecryptableCount += 1;
          if (!messages.some((item) => item.seq === envelope.seq && item.senderId === envelope.sender_id)) {
            messages = [...messages, {
              matchId: match.match_id,
              seq: envelope.seq,
              senderId: envelope.sender_id,
              text: '[unreadable — identity changed or key mismatch]',
              clientTs: envelope.client_ts
            }];
          }
        }
      }
      if (ackable.length) {
        await apiJSON('/api/v1/chat/messages/ack', {
          method: 'POST',
          body: JSON.stringify({ ids: ackable })
        });
      }
      if (undecryptableCount > 0) {
        error = `${undecryptableCount} message(s) could not be decrypted and were kept on the server. Unlock with the right safeword or recover your identity, then check again.`;
      }
    } catch {
      // Transient poll failure: keep local history visible.
    }
  }

  async function send() {
    error = '';
    if (!unlocked || !partnerIdentity) {
      error = 'Unlock chat first.';
      return;
    }
    if (partnerKeyMismatch) {
      error = 'Partner key verification failed: the server fingerprint does not match their key. Message not sent.';
      return;
    }
    const text = draft.trim();
    if (!text) return;
    if (text.length > 2000) {
      error = 'Messages can be at most 2,000 characters.';
      return;
    }
    busy = true;
    try {
      let seq = mySeq++;
      let st = session ?? (await ensureSession());
      if (!st) {
        // Initiator path: fetch partner bundle and establish.
        let bundleHasSpk = false;
        try {
          const bundle = await apiJSON<{
            encryption_public_key: string;
            signed_prekey_public_key?: string;
            signed_prekey_signature?: string;
            one_time_prekey?: { id: number; public_key: string } | null;
            reduced: boolean;
            own_next_seq?: number;
          }>(`/api/v1/chat/bundle/${match.player_id}`);
          // Recovered devices must not restart seq at 0 (#94).
          if (bundle.own_next_seq && bundle.own_next_seq > seq) {
            seq = bundle.own_next_seq;
            mySeq = seq + 1;
          }
          bundleHasSpk = !!(bundle.signed_prekey_public_key && bundle.signed_prekey_signature);
          if (bundle.signed_prekey_public_key && bundle.signed_prekey_signature) {
            const est = await establishInitiator({
              unlocked,
              matchId: match.match_id,
              meId: me,
              partnerId: match.player_id,
              partnerBundle: {
                identityPublicKey: bundle.encryption_public_key,
                signedPrekeyPublicKey: bundle.signed_prekey_public_key,
                signedPrekeySignature: bundle.signed_prekey_signature,
                oneTimePrekeys: bundle.one_time_prekey
                  ? [{ id: bundle.one_time_prekey.id, publicKey: bundle.one_time_prekey.public_key }]
                  : []
              },
              partnerSigningPubB64: partnerIdentity.signing_public_key,
              oneTimeIndex: bundle.one_time_prekey ? 0 : undefined
            });
            st = est.state;
            session = st;
            reducedProtection = st.reduced;
            await saveSession(unlocked, st);
            // First-message header (eph/opk) rides on the envelope below.
            (st as unknown as { pendingEphPub?: string }).pendingEphPub = est.header.ephPub;
          }
        } catch {
          st = null;
        }
        if (bundleHasSpk && !st) {
          // Signed-prekey verification failed (#90): hard-fail instead of
          // silently downgrading to legacy sealing (no forward secrecy).
          error = 'Partner chat keys failed verification — message not sent.';
          return;
        }
      }
      if (st) {
        const sealed = await sealRatchet({ unlocked, state: st, text });
        const pendingEph = (st as unknown as { pendingEphPub?: string }).pendingEphPub;
        const clientTs = new Date().toISOString();
        const { frankSig } = await signFrankV2({
          unlocked,
          matchId: match.match_id,
          senderId: me,
          seq,
          clientTs,
          ciphertext: sealed.ciphertext,
          dhPub: sealed.header.dhPub,
          pn: sealed.header.pn
        });
        await apiJSON('/api/v1/chat/messages', {
          method: 'POST',
          body: JSON.stringify({
            match_id: match.match_id,
            seq,
            client_ts: clientTs,
            ciphertext_b64: b64encode(sealed.ciphertext),
            nonce_b64: b64encode(sealed.nonce),
            frank_sig_b64: b64encode(frankSig),
            header_dh_pub: sealed.header.dhPub,
            header_pn: sealed.header.pn,
            header_opk_id: sealed.header.opkId ?? null,
            header_n: sealed.header.n,
            eph_pub: pendingEph ?? null
          })
        });
        delete (st as unknown as { pendingEphPub?: string }).pendingEphPub;
        const local: LocalMessage = { matchId: match.match_id, seq, senderId: me, text, clientTs };
        await storeLocalMessage(unlocked, local);
        messages = [...messages, local];
        draft = '';
        return;
      }
      const sealed = await sealMessage({
        unlocked,
        partnerEncryptionPublicKey: partnerIdentity.encryption_public_key,
        matchId: match.match_id,
        senderId: me,
        seq,
        text
      });
      await apiJSON('/api/v1/chat/messages', {
        method: 'POST',
        body: JSON.stringify({
          match_id: match.match_id,
          seq,
          client_ts: sealed.clientTs,
          ciphertext_b64: b64encode(sealed.ciphertext),
          nonce_b64: b64encode(sealed.nonce),
          frank_sig_b64: b64encode(sealed.frankSig)
        })
      });
      const local: LocalMessage = { matchId: match.match_id, seq, senderId: me, text, clientTs: sealed.clientTs };
      await storeLocalMessage(unlocked, local);
      messages = [...messages, local];
      draft = '';
    } catch (problem) {
      error = problem instanceof Error ? problem.message : 'Message could not be sent.';
    } finally {
      busy = false;
    }
  }

  async function reportWithScreenshot(file: File | null) {
    if (!file) return;
    const form = new FormData();
    form.append('evidence', file);
    form.append('match_id', match.match_id);
    try {
      const upload = await api('/api/v1/safety/chat-evidence', { method: 'POST', body: form });
      const { evidence_id: evidenceId } = (await upload.json()) as { evidence_id: string };
      await apiJSON('/api/v1/reports', {
        method: 'POST',
        body: JSON.stringify({
          target_id: match.player_id,
          category: 'chat_abuse',
          details: '',
          evidence_id: evidenceId,
          match_id: match.match_id
        })
      });
      showToast('Report sent with your screenshot. Thank you.');
    } catch (problem) {
      error = problem instanceof Error ? problem.message : 'Report could not be sent.';
    }
  }

  $: state = match.chat_state ?? 'none';
  $: iRequested = match.chat_requested_by === me;
</script>

<section class="sheet-card stack" aria-labelledby="chat-title">
  <div class="d-flex align-items-center gap-2">
    <Icon name="chat-dots" />
    <h2 id="chat-title" class="mb-0">Chat</h2>
  </div>

  {#if unsupported}
    <p class="muted mb-0">Your browser cannot run encrypted chat here. You can still share socials as usual.</p>
  {:else if !chatEnabled && !identityReady}
    <p class="muted mb-0">
      Chat is off. Turn it on in your profile, agree to the <a href="/chat-policy">chat privacy document</a>,
      and set a safeword on this device.
    </p>
  {:else if state === 'declined'}
    <p class="notice mb-0">Chat was declined for this match. Socials remain the way to talk.</p>
  {:else if state === 'none'}
    <p class="muted mb-0">Prefer to chat here instead of swapping socials? Both of you need chat on first.</p>
    <button class="btn btn-outline-primary align-self-start" disabled={busy} onclick={() => transition('request')}>
      Ask to chat here instead
    </button>
  {:else if state === 'requested' && iRequested}
    <p class="notice mb-0">Waiting for {match.display_name} to accept chat. Socials are still available meanwhile.</p>
  {:else if state === 'requested'}
    <p class="muted mb-0">{match.display_name} would like to chat here instead of swapping socials.</p>
    <div class="d-flex flex-wrap gap-2">
      <button class="btn btn-primary" disabled={busy} onclick={() => transition('accept')}>Accept chat</button>
      <button class="btn btn-outline-secondary" disabled={busy} onclick={() => transition('decline')}>Decline — socials only</button>
    </div>
  {:else if state === 'active'}
    {#if !unlocked}
      {#if needsRecovery}
        <form class="stack" onsubmit={(event) => { event.preventDefault(); void recoverNow(); }}>
          <p class="muted mb-0">
            Chat is set up on another device. Recover it here with your recovery code,
            then choose a safeword for this device. Message history stays on your other
            device — new messages will sync here.
          </p>
          <label>
            Recovery code
            <input class="form-control" type="password" autocomplete="off" bind:value={recoveryCodeInput} required />
          </label>
          <label>
            New safeword for this device (4+ words)
            <input class="form-control" type="password" autocomplete="new-password" bind:value={newSafewordInput} required />
          </label>
          <button class="btn btn-primary align-self-start" type="submit" disabled={busy}>Recover chat here</button>
        </form>
      {:else}
        <form class="stack" onsubmit={(event) => { event.preventDefault(); void unlockNow(); }}>
          <label>
            Safeword
            <input class="form-control" type="password" autocomplete="current-password" bind:value={safeword} required />
          </label>
          <button class="btn btn-primary align-self-start" type="submit">Unlock chat</button>
        </form>
      {/if}
    {:else}
      {#if partnerIdentity}
        <p class="muted mb-0">
          Safety number <code>{(partnerComputedFingerprint || partnerIdentity.fingerprint).slice(0, 8)}…{(partnerComputedFingerprint || partnerIdentity.fingerprint).slice(-8)}</code>
          · messages are end-to-end encrypted with forward secrecy
          {#if identityChanged}
            · <strong>identity changed — verify before trusting old threads</strong>
            <button class="btn btn-outline-secondary btn-sm ms-1" type="button" onclick={acknowledgePartnerIdentity}>
              I recognise this new identity
            </button>
          {/if}
        </p>
      {/if}
      {#if reducedProtection}
        <p class="notice mb-0" role="status">
          Reduced protection: your partner had no one-time prekeys left, so this conversation
          started with the signed prekey only. It remains encrypted; future sessions will use
          one-time prekeys again once replenished.
        </p>
      {/if}
      <div class="chat-thread" aria-live="polite">
        {#each messages as message (message.senderId + ':' + message.seq)}
          <p class:mine={message.senderId === me} class="chat-bubble">{message.text}</p>
        {:else}
          <p class="muted mb-0">No messages yet. Say hello — it can only be read by the two of you.</p>
        {/each}
      </div>
      <form class="d-flex gap-2" onsubmit={(event) => { event.preventDefault(); void send(); }}>
        <label class="visually-hidden" for="chat-draft">Message</label>
        <input id="chat-draft" class="form-control" maxlength="2000" placeholder="Write a message…" bind:value={draft} autocomplete="off" />
        <button class="btn btn-primary" type="submit" disabled={busy || !draft.trim()}>Send</button>
        <button class="btn btn-outline-secondary" type="button" onclick={() => void pollRemote()}>Check for new</button>
      </form>
      <p class="muted mb-0">
        Something wrong? Take a screenshot of the conversation and
        <label class="report-link">
          report it with evidence
          <input type="file" accept="image/*" class="visually-hidden"
            onchange={(event) => void reportWithScreenshot((event.currentTarget as HTMLInputElement).files?.[0] ?? null)} />
        </label>
      </p>
    {/if}
  {/if}

  {#if recoveryCodeShown}
    <div class="notice stack" role="alert">
      <p class="mb-0">
        <strong>Save your recovery code now</strong> — it cannot be shown again, and
        without it (plus your safeword) you cannot recover chat on a new device:
      </p>
      <code class="recovery-code">{recoveryCodeShown}</code>
      <label class="form-check">
        <input class="form-check-input" type="checkbox" bind:checked={recoverySaved} />
        <span class="form-check-label">I have saved my recovery code somewhere safe.</span>
      </label>
    </div>
  {/if}

  {#if needsRecovery && state === 'active'}
    <!-- Recovery form is shown in the active thread above (#49). -->
  {:else if !identityReady && chatEnabled && state !== 'declined' && !serverIdentityExists}
    <form class="stack mt-2" onsubmit={(event) => { event.preventDefault(); void setupIdentity(); }}>
      <p class="muted mb-0">
        First time on this device: agree to the <a href="/chat-policy">chat privacy document (chat-v1)</a>,
        then choose a safeword of at least 4 words. It never leaves this device.
      </p>
      <label class="form-check">
        <input class="form-check-input" type="checkbox" bind:checked={consentAgreed} />
        <span class="form-check-label">I have read and agree to the chat privacy document.</span>
      </label>
      <label>
        Safeword (4+ words)
        <input class="form-control" type="password" autocomplete="new-password" bind:value={safeword} required />
      </label>
      <button class="btn btn-primary align-self-start" type="submit" disabled={busy || !consentAgreed}>
        Set up chat on this device
      </button>
      <p class="muted mb-0">With the code plus your safeword you can recover chat on a new device. Without either, local history is lost.</p>
    </form>
  {/if}

  {#if error}<p class="alert alert-danger py-2 mb-0" role="alert">{error}</p>{/if}
</section>

<style>
  .chat-thread {
    display: flex;
    flex-direction: column;
    gap: 0.4rem;
    max-height: 22rem;
    overflow-y: auto;
  }

  .chat-bubble {
    align-self: flex-start;
    max-width: 85%;
    margin: 0;
    padding: 0.5rem 0.75rem;
    border: 1px solid var(--line);
    border-radius: 14px;
    background: var(--surface-2);
    overflow-wrap: anywhere;
  }

  .chat-bubble.mine {
    align-self: flex-end;
    background: var(--court-deep);
    border-color: var(--court-deep);
    color: #fff;
  }

  .report-link {
    color: var(--link);
    font-weight: 700;
    text-decoration: underline;
    cursor: pointer;
  }
</style>
