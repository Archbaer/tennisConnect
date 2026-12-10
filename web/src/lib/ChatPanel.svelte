<script lang="ts">
  import { api, apiJSON, type ChatEnvelope, type ChatIdentity, type Match, type Profile } from '#lib/api';
  import {
    b64decode,
    b64encode,
    createIdentity,
    hasLocalIdentity,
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
    type UnlockedIdentity
  } from '#lib/chatCrypto';
  import { showToast } from '#lib/toasts';

  export let match: Match;
  export let me: string; // current user id

  let profileChecked = false;
  let chatEnabled = false;
  let identityReady = false;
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
      identityReady = await hasLocalIdentity();
      if (chatEnabled && identityReady) {
        const mine = await localFingerprint();
        void mine;
      }
      if (match.chat_state === 'active') {
        await loadPartner();
      }
    } catch {
      // Panel stays in its fallback state.
    }
  }

  async function loadPartner() {
    try {
      partnerIdentity = await apiJSON<ChatIdentity>(`/api/v1/chat/identity/${match.player_id}`);
      const stored = localStorage.getItem(`chat-fp-${match.match_id}`);
      if (stored && stored !== partnerIdentity.fingerprint) identityChanged = true;
      if (partnerIdentity) localStorage.setItem(`chat-fp-${match.match_id}`, partnerIdentity.fingerprint);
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
      if (!consentAgreed) {
        await agreeConsent();
      }
      const words = safeword.trim().split(/\s+/).filter(Boolean);
      if (words.length < 4) {
        error = 'Choose a safeword of at least 4 words. You will need it on every device.';
        return;
      }
      const created = await createIdentity(safeword.trim());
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
      await requestPersistentStorage();
      identityReady = true;
      unlocked = await unlockIdentity(safeword.trim());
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
      await refreshHistory();
      showToast('Chat unlocked.');
    } catch {
      error = 'That safeword does not unlock chat on this device.';
    } finally {
      safeword = '';
    }
  }

  async function recoverNow() {
    error = '';
    try {
      const recovery = await apiJSON<{ wrapped_key_b64: string; salt_b64: string }>('/api/v1/chat/recovery');
      const own = await apiJSON<ChatIdentity & { exists: boolean }>('/api/v1/chat/identity/me');
      if (!own.exists || !own.encryption_public_key) {
        error = 'No published chat identity to recover. Set up chat on your original device first.';
        return;
      }
      unlocked = await unlockWithRecovery(safeword.trim(), recovery.wrapped_key_b64, recovery.salt_b64, {
        encryptionPublicKey: own.encryption_public_key,
        signingPublicKey: own.signing_public_key,
        fingerprint: own.fingerprint
      });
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

  async function transition(action: 'request' | 'accept' | 'decline') {
    busy = true;
    error = '';
    try {
      await apiJSON(`/api/v1/matches/${match.match_id}/chat/${action}`, { method: 'POST' });
      match = { ...match, chat_state: action === 'accept' ? 'active' : action === 'decline' ? 'declined' : 'requested' };
      if (match.chat_state === 'active') await loadPartner();
      showToast(action === 'request' ? 'Chat request sent.' : action === 'accept' ? 'Chat is on.' : 'Chat declined. Socials only.');
    } catch (problem) {
      error = problem instanceof Error ? problem.message : 'That did not work.';
    } finally {
      busy = false;
    }
  }

  async function pollRemote() {
    if (!unlocked || !partnerIdentity || match.chat_state !== 'active') return;
    try {
      const page = await apiJSON<{ messages: ChatEnvelope[] }>(
        `/api/v1/chat/messages?match_id=${encodeURIComponent(match.match_id)}`
      );
      remoteEnvelopes = page.messages;
      for (const envelope of remoteEnvelopes) {
        if (envelope.sender_id === me) continue;
        try {
          const text = await openMessage({
            unlocked,
            partnerEncryptionPublicKey: partnerIdentity.encryption_public_key,
            matchId: match.match_id,
            seq: envelope.seq,
            ciphertext: b64decode(envelope.ciphertext_b64),
            nonce: b64decode(envelope.nonce_b64)
          });
          const local: LocalMessage = {
            matchId: match.match_id,
            seq: envelope.seq,
            senderId: envelope.sender_id,
            text,
            clientTs: envelope.client_ts
          };
          await storeLocalMessage(unlocked, local);
          if (!messages.some((item) => item.seq === envelope.seq && item.senderId === envelope.sender_id)) {
            messages = [...messages, local].sort((a, b) => a.seq - b.seq);
          }
        } catch {
          // Undecryptable envelope (key rotation): keep a placeholder.
          messages = [...messages, {
            matchId: match.match_id,
            seq: envelope.seq,
            senderId: envelope.sender_id,
            text: '[unreadable — identity changed or key mismatch]',
            clientTs: envelope.client_ts
          }];
        }
      }
      if (remoteEnvelopes.length) {
        await apiJSON('/api/v1/chat/messages/ack', {
          method: 'POST',
          body: JSON.stringify({ ids: remoteEnvelopes.map((item) => item.id) })
        });
        remoteEnvelopes = [];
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
    const text = draft.trim();
    if (!text) return;
    if (text.length > 2000) {
      error = 'Messages can be at most 2,000 characters.';
      return;
    }
    busy = true;
    try {
      const seq = mySeq++;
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
    try {
      const upload = await api('/api/v1/safety/chat-evidence', { method: 'POST', body: form });
      const { evidence_id: evidenceId } = (await upload.json()) as { evidence_id: string };
      await apiJSON('/api/v1/reports', {
        method: 'POST',
        body: JSON.stringify({
          target_id: match.player_id,
          category: 'chat_abuse',
          details: '',
          evidence_id: evidenceId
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
    <i class="bi bi-chat-dots" aria-hidden="true"></i>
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
      <form class="stack" onsubmit={(event) => { event.preventDefault(); void unlockNow(); }}>
        <label>
          Safeword
          <input class="form-control" type="password" autocomplete="current-password" bind:value={safeword} required />
        </label>
        <div class="d-flex flex-wrap gap-2">
          <button class="btn btn-primary" type="submit">Unlock chat</button>
          <button class="btn btn-outline-secondary" type="button" onclick={recoverNow}>Use recovery code instead</button>
        </div>
      </form>
    {:else}
      {#if partnerIdentity}
        <p class="muted mb-0">
          Safety number <code>{partnerIdentity.fingerprint.slice(0, 8)}…{partnerIdentity.fingerprint.slice(-8)}</code>
          · messages are end-to-end encrypted
          {#if identityChanged}· <strong>identity changed — verify before trusting old threads</strong>{/if}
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

  {#if !identityReady && chatEnabled && state !== 'declined'}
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
      {#if recoveryCodeShown}
        <p class="notice mb-0">
          Recovery code (save it somewhere safe — it cannot be shown again): <code>{recoveryCodeShown}</code>
        </p>
      {/if}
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
