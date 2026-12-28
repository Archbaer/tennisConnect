<script lang="ts">
  import { tick } from 'svelte';
  import { sampleFlight, type FlightTone } from '#lib/reactionMotion';

  let dialog: HTMLDialogElement;
  let heading = $state('');
  let tone = $state<FlightTone>('like');
  let playing = $state(false);
  let running = 0;

  export async function play(presentation: { tone: FlightTone; title: string }): Promise<void> {
    running += 1;
    const current = running;
    tone = presentation.tone;
    heading = presentation.title;
    if (!dialog.open) dialog.showModal();
    await tick();
    dialog.querySelectorAll<HTMLElement>('.ball-flight').forEach((element) => {
      element.getAnimations().forEach((animation) => animation.cancel());
    });
    const delays = [135, 90, 45, 0];
    if (!matchMedia('(prefers-reduced-motion: reduce)').matches) {
      dialog.querySelectorAll<HTMLElement>('.ball-flight').forEach((element, index) => {
        element.animate(sampleFlight(tone), { duration: 3200, delay: delays[index] ?? 0, easing: 'linear', fill: 'both' });
      });
    }
    playing = false;
    await tick();
    void dialog.offsetWidth;
    playing = true;
    await tick();
    const animations = dialog.getAnimations({ subtree: true });
    if (animations.length === 0) {
      await new Promise((resolve) => setTimeout(resolve, 650));
    } else {
      await Promise.allSettled(animations.map((animation) => animation.finished));
      await new Promise((resolve) => setTimeout(resolve, 220));
    }
    playing = false;
    if (current === running && dialog.open) dialog.close();
  }

  export function close(): void {
    running += 1;
    playing = false;
    if (dialog?.open) dialog.close();
  }
</script>

<dialog bind:this={dialog} class="reaction-layer" class:playing={playing} data-tone={tone} aria-labelledby="reaction-title" oncancel={(event) => event.preventDefault()}>
  <div class="reaction-scene">
    <div class="scene-heading"><div class="result-symbol" aria-hidden="true">{tone === 'like' ? '✓' : '×'}</div><h2 id="reaction-title">{heading}</h2></div>
    <svg class="court" viewBox="0 0 500 620" aria-hidden="true">
      <defs>
        <linearGradient id="outer-surface-v5" x1="0" y1="0" x2="1" y2="1"><stop stop-color="#347e60"/><stop offset="1" stop-color="#1d5742"/></linearGradient>
        <linearGradient id="inner-surface-v5" x1="0" y1="0" x2="1" y2="1"><stop stop-color="#69a977"/><stop offset=".55" stop-color="#4e9569"/><stop offset="1" stop-color="#3e805b"/></linearGradient>
        <pattern id="surface-grain-v5" width="13" height="13" patternUnits="userSpaceOnUse"><circle cx="2" cy="4" r=".8" fill="#fff" opacity=".045"/><circle cx="9" cy="10" r=".7" fill="#102e22" opacity=".09"/></pattern>
        <pattern id="net-mesh-v5" width="12" height="8" patternUnits="userSpaceOnUse"><path d="M0 0L12 8M12 0L0 8" stroke="#e8ece7" stroke-width=".6" opacity=".65"/></pattern>
        <radialGradient id="ball-fill-v5" cx="32%" cy="26%"><stop stop-color="#f2ff97"/><stop offset=".65" stop-color="#d9ff43"/><stop offset="1" stop-color="#8ca923"/></radialGradient>
        <pattern id="racket-string-grid" width="2.4" height="2.4" patternUnits="userSpaceOnUse"><path d="M2.4 0H0V2.4" fill="none" stroke="#eef5f2" stroke-width=".5" opacity=".92"/></pattern>
      </defs>
      <rect x="18" y="12" width="464" height="596" rx="24" fill="#173c30" opacity=".35" transform="translate(0 5)"/>
      <rect x="18" y="12" width="464" height="596" rx="24" fill="url(#outer-surface-v5)"/>
      <rect x="18" y="12" width="464" height="596" rx="24" fill="url(#surface-grain-v5)"/>
      <rect x="110" y="50" width="280" height="520" fill="url(#inner-surface-v5)"/>
      <rect x="110" y="50" width="280" height="520" fill="url(#surface-grain-v5)"/>
      <g fill="none" stroke="#f7f7e9" stroke-width="3">
        <rect x="110" y="50" width="280" height="520"/>
        <line x1="148" y1="50" x2="148" y2="570"/><line x1="352" y1="50" x2="352" y2="570"/>
        <line x1="148" y1="170" x2="352" y2="170"/><line x1="148" y1="450" x2="352" y2="450"/>
        <line x1="250" y1="170" x2="250" y2="450"/>
        <line x1="250" y1="50" x2="250" y2="62"/><line x1="250" y1="558" x2="250" y2="570"/>
      </g>
      <rect x="107" y="305" width="286" height="10" fill="url(#net-mesh-v5)"/>
      <line x1="107" y1="305" x2="393" y2="305" stroke="#fff" stroke-width="3"/><line x1="107" y1="315" x2="393" y2="315" stroke="#183e32" stroke-width="2" opacity=".55"/>
      <g fill="#e5e9e3" stroke="#183e32" stroke-width="2"><rect x="104" y="301" width="6" height="18" rx="2"/><rect x="390" y="301" width="6" height="18" rx="2"/></g>
      <text class="out-label" x="410" y="249" fill="#fff" font-size="15" font-weight="900">OUT</text>
      <g transform="translate(40 0)">
        <g class="opponent-model">
          <ellipse cx="313" cy="216" rx="22" ry="7" fill="#183e32" opacity=".18"/>
          <path d="M304 195C303 201 299 207 295 211L289 214L290 218L301 216C306 211 310 205 311 199Z" fill="#bd8565"/>
          <path d="M316 196C318 202 323 207 328 210L334 211L337 207L330 205L323 197Z" fill="#dea47d"/>
          <path d="M288 211L294 211L300 217L299 220L287 219L284 216Z" fill="#edf2ef" stroke="#81968c" stroke-width=".8"/>
          <path d="M329 204L335 205L342 208L342 211L334 214L326 211Z" fill="#edf2ef" stroke="#81968c" stroke-width=".8"/>
          <path d="M302 191L322 192L324 202L316 204L312 199L309 205L299 202Z" fill="#244b5b"/>
          <path d="M300 178C305 175 315 175 321 178C326 180 328 185 325 192L321 199C315 202 306 200 302 197L297 187C296 183 297 180 300 178Z" fill="#74b6cc"/>
          <path d="M300 179C303 178 305 178 307 179L304 198L300 196L296 186C296 182 297 180 300 179Z" fill="#559ab7"/>
          <path d="M302 181C299 181 297 183 295 186L289 192C287 195 290 198 293 196L300 191L306 184Z" fill="#dea47d"/>
          <path d="M307 171L316 171L317 180L307 180Z" fill="#bd8565"/>
          <path d="M305 157C311 153 319 156 321 162L321 169L317 176L309 177L305 172L301 168L303 161Z" fill="#dea47d"/>
          <path d="M303 168C300 163 302 156 307 154C315 151 323 156 324 162L321 166C316 160 311 160 305 164Z" fill="#244b5b"/>
          <path d="M303 165L299 169L305 171" fill="#dea47d"/>
          <path d="M304 165L305 165" stroke="#183e32" stroke-width="1.2" stroke-linecap="round"/>
          <path d="M321 165Q324 167 321 170" fill="none" stroke="#bd8565" stroke-width="1.2"/>
          <path d="M301 190Q307 188 312 189M318 194L320 187" fill="none" stroke="#d2edf5" stroke-width="1.2" opacity=".62"/>
          <g transform="translate(320 182)">
            <g class="opponent-arm-racket">
              <path d="M-2 -3C1 -4 3 -2 5 0L10 5C12 7 11 10 9 11C7 12 5 10 4 8L0 4C-3 3-4 0-2-3Z" fill="#dea47d"/>
              <path d="M0 -2L6 6" fill="none" stroke="#efc39f" stroke-width="1.2"/>
              <ellipse cx="6" cy="8" rx="3.8" ry="3.2" fill="#bd8565"/>
              <g transform="translate(6 8)">
                <g class="opponent-wrist">
                  <path d="M1 -1L6 -8" stroke="#244b5b" stroke-width="3.2" stroke-linecap="round"/>
                  <path d="M1 -1L6 -8" stroke="#e7ece9" stroke-width="1" stroke-dasharray="1 1.4"/>
                  <g transform="translate(11 -19) rotate(28)">
                    <ellipse rx="7.1" ry="11.1" fill="url(#racket-string-grid)" opacity=".94"/>
                    <ellipse rx="8" ry="12" fill="none" stroke="#244b5b" stroke-width="3"/>
                    <ellipse rx="6.7" ry="10.7" fill="none" stroke="#f2f0e7" stroke-width=".65" opacity=".72"/>
                  </g>
                </g>
              </g>
            </g>
          </g>
        </g>
        <g class="striker-body">
          <ellipse cx="204" cy="537" rx="34" ry="10" fill="#183e32" opacity=".2"/>
          <path d="M188 516C186 523 182 529 177 533L170 537L173 542L184 538C191 533 197 527 199 520Z" fill="#bd8565"/>
          <path d="M207 519C212 524 216 530 222 534L231 539L235 535L226 526L217 515Z" fill="#dea47d"/>
          <path d="M169 533L176 534L184 539L184 543L171 544L165 540L165 537Z" fill="#edf2ef" stroke="#81968c" stroke-width=".8"/>
          <path d="M229 533L235 533L244 536L245 540L238 543L227 540L224 536Z" fill="#edf2ef" stroke="#81968c" stroke-width=".8"/>
          <path d="M189 508L216 509L219 521L208 524L203 517L199 524L187 520Z" fill="#233d37"/>
          <path d="M190 486C196 483 207 483 214 486C219 488 222 491 221 497L216 514C209 519 197 519 190 515L186 498C185 492 186 489 190 486Z" fill="#c4e64d"/>
          <path d="M190 487C193 486 196 485 198 486L195 516L190 514L186 498C185 492 187 489 190 487Z" fill="#9bbb3e"/>
          <path d="M192 488C187 487 183 491 179 496L169 504C165 507 166 511 170 512L183 506L193 499L198 491Z" fill="#dea47d"/>
          <path d="M197 478L208 479L209 488L197 489Z" fill="#bd8565"/>
          <path d="M198 461C205 458 213 462 215 469L214 476L210 483L202 485L197 480L193 475L195 467Z" fill="#dea47d"/>
          <path d="M193 475C189 467 193 460 200 458C208 456 216 460 219 466L215 471C209 465 203 465 197 470L195 477Z" fill="#183e32"/>
          <path d="M214 470L217 475L212 478" fill="#dea47d"/>
          <path d="M208 469L209 469" stroke="#183e32" stroke-width="1.2" stroke-linecap="round"/>
          <path d="M196 470Q192 472 195 476" fill="none" stroke="#bd8565" stroke-width="1.3"/>
          <path d="M195 496Q202 494 209 496M210 514L214 503" fill="none" stroke="#efffb1" stroke-width="1.4" opacity=".66"/>
          <path d="M190 488Q195 485 199 486M209 485Q216 486 220 491" fill="none" stroke="#e4f78f" stroke-width="1.2"/>
        </g>
        <g transform="translate(216 492)">
          <g class="hitting-arm-racket">
            <path d="M-2 -4C2 -5 5 -3 7 0L13 6C15 8 14 12 11 14C9 15 7 13 5 11L0 5C-3 3-5 0-2-4Z" fill="#dea47d"/>
            <path d="M-1 -3L8 9" fill="none" stroke="#efc39f" stroke-width="1.3"/>
            <ellipse cx="9" cy="10" rx="4.8" ry="3.7" fill="#bd8565"/>
            <g transform="translate(9 10)">
              <g class="striker-wrist">
                <path d="M1 -2L5 -8" stroke="#244b3b" stroke-width="4" stroke-linecap="round"/>
                <path d="M1 -2L5 -8" stroke="#e7ece9" stroke-width="1.2" stroke-dasharray="1 1.4"/>
                <g transform="translate(8 -20) rotate(18)">
                  <ellipse rx="8.9" ry="12.9" fill="url(#racket-string-grid)" opacity=".94"/>
                  <ellipse rx="10" ry="14" fill="none" stroke="#244b3b" stroke-width="3.5"/>
                  <ellipse rx="8.4" ry="12.4" fill="none" stroke="#f2f0e7" stroke-width=".8" opacity=".72"/>
                </g>
              </g>
            </g>
          </g>
        </g>
        <g class="flight trail trail-three ball-flight"><circle cx="233" cy="482" r="6" fill="#e2ff66"/></g>
        <g class="flight trail trail-two ball-flight"><circle cx="233" cy="482" r="6.5" fill="#e2ff66"/></g>
        <g class="flight trail trail-one ball-flight"><circle cx="233" cy="482" r="7" fill="#e2ff66"/></g>
        <g class="flight ball-flight">
          <ellipse class="ball-shadow" cx="233" cy="488" rx="9" ry="4" fill="#102d22" opacity=".32"/>
          <g class="ball-body"><circle cx="233" cy="482" r="8" fill="url(#ball-fill-v5)" stroke="#365124" stroke-width="1.2"/><g class="ball-seam"><path d="M228 475Q237 481 229 488M238 476Q229 482 237 489" fill="none" stroke="#58762f" stroke-width="1.3"/></g></g>
        </g>
      </g>
    </svg>
  </div>
</dialog>

<style>
.reaction-layer { inset:0; width:100vw; height:100dvh; max-width:100vw; max-height:100dvh; margin:0; padding:12px; border:0; overflow:auto; background:#126a43; color:#fff; }
  .reaction-layer[data-tone="pass"] { background:#a8232e; }
  .reaction-layer::backdrop { background:#126a43; }
  .reaction-layer[data-tone="pass"]::backdrop { background:#a8232e; }
  .reaction-scene { width:min(560px,97vw); margin:0 auto; text-align:center; }
  .scene-heading { display:flex; align-items:center; justify-content:center; gap:12px; min-height:55px; }
  .result-symbol { display:grid; place-items:center; flex:none; width:46px; height:46px; border:3px solid #fff; border-radius:50%; background:#147342; color:#fff; font-size:29px; font-weight:900; }
  .reaction-layer[data-tone="pass"] .result-symbol { background:#b4232d; }
  .scene-heading h2 { margin:0; color:#fff; font-size:clamp(26px,6vw,38px); }
  .court { display:block; width:100%; height:auto; max-height:67dvh; margin:0 auto; border-radius:20px; background:#225f49; box-shadow:0 18px 50px rgba(0,0,0,.25); }
  .flight { transform:translate(0,0); transform-box:fill-box; transform-origin:center; }
  .reaction-layer[data-tone="like"] .ball-flight { transform:translate(94px,-392px); }
  .reaction-layer[data-tone="pass"] .ball-flight { transform:translate(170px,-318px); }
  .ball-body, .ball-shadow, .ball-seam { transform-box:fill-box; transform-origin:center; }
  .trail { opacity:0; }
  .out-label { display:none; }
  .reaction-layer[data-tone="pass"] .out-label { display:block; }
  .opponent-model { transform:translate(0,0); }
  .hitting-arm-racket { transform:rotate(24deg); transform-box:view-box; transform-origin:0 0; }
  .opponent-arm-racket { transform:rotate(-18deg); transform-box:view-box; transform-origin:0 0; }
  .striker-wrist, .opponent-wrist { transform:rotate(-8deg); transform-box:view-box; transform-origin:0 0; }
  .opponent-wrist { transform:rotate(0); }
  .striker-body { transform:translate(0,0); }
  @keyframes racket-hit { 0%,15% { transform:rotate(-24deg); } 22% { transform:rotate(0); } 34%,100% { transform:rotate(24deg); } }
  @keyframes wrist-release { 0%,15% { transform:rotate(12deg); } 22% { transform:rotate(0); } 34%,100% { transform:rotate(-8deg); } }
  @keyframes body-drive { 0%,14%,44%,100% { transform:translate(0,0); } 19% { transform:translate(1px,-2px); } 22% { transform:translate(2px,-3px); } 32% { transform:translate(0,2px); } }
  @keyframes opponent-late { 0%,64% { transform:translate(0,0); } 77%,100% { transform:translate(10px,-8px); } }
  @keyframes opponent-reach { 0%,62% { transform:rotate(0); } 78%,100% { transform:rotate(-32deg); } }
  @keyframes ball-height-like { 0%,18% { transform:scale(1); } 30% { transform:scale(1.18); } 46% { transform:scale(1.4); } 60% { transform:scale(1.25); } 66% { transform:scale(1.08); } 67.8% { transform:scale(1.08); } 68.3% { transform:scale(1.36,.46); } 69.3% { transform:scale(.96,1.14); } 75% { transform:scale(1.19); } 100% { transform:scale(.9); } }
  @keyframes ball-height-pass { 0%,18% { transform:scale(1); } 30% { transform:scale(1.18); } 48% { transform:scale(1.42); } 61% { transform:scale(1.22); } 65.7% { transform:scale(1.06); } 66.3% { transform:scale(1.36,.46); } 67.3% { transform:scale(.96,1.14); } 74% { transform:scale(1.16); } 100% { transform:scale(1); } }
  @keyframes ball-spin { from { transform:rotate(0); } to { transform:rotate(900deg); } }
  @keyframes flight-shadow { 0%,22% { transform:scale(1); opacity:.32; } 52% { transform:scale(1.65); opacity:.12; } 66% { transform:scale(1.2); opacity:.4; } 68% { transform:scale(1.45); opacity:.46; } 78%,100% { transform:scale(1); opacity:.28; } }
  @keyframes trail-life { 0%,22% { opacity:0; } 30%,82% { opacity:.42; } 100% { opacity:0; } }
  @keyframes scene-enter { from { opacity:0; transform:translateY(8px); } to { opacity:1; transform:translateY(0); } }
  @keyframes result-pop { 0%,88% { transform:scale(.8); opacity:0; } 100% { transform:scale(1); opacity:1; } }
  @keyframes next-card { from { opacity:.4; transform:translateX(22px); } to { opacity:1; transform:translateX(0); } }
  @media (prefers-reduced-motion: no-preference) {
    :global(.reaction-layer.playing .reaction-scene) { animation:scene-enter 280ms ease-out both; }
    :global(.reaction-layer.playing .hitting-arm-racket) { animation:racket-hit 3.2s ease-in-out both; }
    :global(.reaction-layer.playing .striker-wrist) { animation:wrist-release 3.2s ease-in-out both; }
    :global(.reaction-layer.playing .striker-body) { animation:body-drive 3.2s ease-in-out both; }
    :global(.reaction-layer.playing .trail) { animation:trail-life 3.2s linear both; }
    :global(.reaction-layer.playing .trail-one) { animation-delay:45ms; }
    :global(.reaction-layer.playing .trail-two) { animation-delay:90ms; }
    :global(.reaction-layer.playing .trail-three) { animation-delay:135ms; }
    :global(.reaction-layer.playing[data-tone="like"] .ball-body) { animation:ball-height-like 3.2s linear both; }
    :global(.reaction-layer.playing[data-tone="pass"] .ball-body) { animation:ball-height-pass 3.2s linear both; }
    :global(.reaction-layer.playing .ball-seam) { animation:ball-spin 3.2s linear both; }
    :global(.reaction-layer.playing .ball-shadow) { animation:flight-shadow 3.2s linear both; }
    :global(.reaction-layer.playing .opponent-model) { animation:opponent-late 3.2s ease-out both; }
    :global(.reaction-layer.playing .opponent-arm-racket) { animation:opponent-reach 3.2s ease-out both; }
    :global(.reaction-layer.playing .result-symbol) { animation:result-pop 3.2s ease-out both; }
  }

</style>
