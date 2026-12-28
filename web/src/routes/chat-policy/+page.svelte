<script lang="ts">
  import { apiJSON } from '#lib/api';

  async function agree() {
    await apiJSON('/api/v1/chat/consent', {
      method: 'POST',
      body: JSON.stringify({ version: 'chat-v1' })
    });
    window.location.href = '/settings';
  }
</script>

<svelte:head>
  <title>Chat privacy &amp; safety · Tennis Connect</title>
</svelte:head>

<section class="page narrow stack">
  <header class="page-head">
    <div>
      <p class="kicker">Document chat-v1</p>
      <h1>Chat privacy &amp; safety</h1>
      <p class="muted mb-0">Please read this before turning on in-app chat.</p>
    </div>
  </header>

  <div class="sheet-card stack">
    <h2>What chat is</h2>
    <p>
      In-app chat is <strong>optional and off by default</strong>. It only opens when two matched players
      both agree — one asks, the other accepts. Declining leaves the usual socials flow untouched.
    </p>

    <h2>Encryption</h2>
    <p>
      Messages are end-to-end encrypted on your device. Tennis Connect servers relay and briefly store
      only ciphertext envelopes and signatures; we cannot read your messages, and we do not moderate chat
      content automatically the way we screen bios and profile contact details.
    </p>

    <h2>What the server still sees</h2>
    <ul>
      <li>Who you chat with and when (metadata needed to deliver messages).</li>
      <li>Ciphertext sizes (padded to fixed buckets) and delivery times.</li>
      <li>Your public keys and a key fingerprint — never your private keys or safeword.</li>
      <li>Franking signatures for each message, kept for 90 days to verify abuse reports.</li>
    </ul>

    <h2>Your safeword is the only key</h2>
    <p>
      Your private keys live only on devices where you enter your safeword (4+ words). We cannot recover
      them for you. If you forget the safeword and lose your recovery code, chat history on that device
      is gone and a new identity is created (your partner will see an identity-changed warning).
      Anyone holding an unlocked device can read your chat.
    </p>

    <h2>Contact details</h2>
    <p>
      The ban on phone numbers, emails and social handles in <strong>profiles still applies
      everywhere</strong>. Inside chat, sharing contact details is your own responsibility and outside
      that protection — please think before you share.
    </p>

    <h2>Screenshots &amp; strikes</h2>
    <p>
      Your conversation partner can screenshot anything you send. Abuse reports in chat must include a
      screenshot as evidence; moderators verify reported messages cryptographically using the franking
      signature before acting. A first proven report watchlists your account (you will be told); a
      second proven report deletes the account and blacklists its credentials.
    </p>

    <h2>Your control</h2>
    <p>
      Turn chat off any time in your profile. Deleting your account removes your identity keys and
      chat data. You can also block a player at any time, which closes the match immediately.
    </p>

    <button class="btn btn-primary align-self-start" onclick={agree}>
      I have read and agree to chat-v1
    </button>
  </div>
</section>
