<script lang="ts">
  import InfoTip from "../InfoTip.svelte";
  import type * as app from "$models/app";
  import {
    CheckGraXpert,
    CheckNativeStacker,
    GetStackingOptions,
    GetStackPlan,
    StartNightStacks,
    StartProjectStack,
  } from "$app";
  import Modal from "../Modal.svelte";
  import FrameFilters from "./FrameFilters.svelte";
  import { joinPath } from "../../lib/projects/frames";
  import {
    markStarted,
    WEIGHTING_LABELS,
    formatTotalExposure,
  } from "../../lib/projects/stacking.svelte";
  import { plural } from "../../lib/utils";

  interface Props {
    project: app.Project;
    rootFolder: string;
    /** Nightly projects: the sessions to stack. */
    sessions?: app.NightSession[];
    onclose: () => void;
    onstarted: () => void;
  }
  let { project, rootFolder, sessions = [], onclose, onstarted }: Props = $props();

  // svelte-ignore state_referenced_locally
  const nightly = project.kind === "nightly";
  const MODELS = ["S30", "S30 Pro", "S50", "S50 Pro"];

  let opts = $state<app.StackingOptions | null>(null);
  let plan = $state<app.StackPlan | null>(null);
  let loadError = $state("");
  let planError = $state("");
  let starting = $state(false);
  let error = $state("");
  /** Nightly: destination as a subfolder of the library root. */
  let destSub = $state("individual_stacks");
  let confirmDelete = $state(false);
  /** Whether GraXpert can be found (null until checked). */
  let graxpert = $state<app.GraXpertInfo | null>(null);
  /** Whether eirin-stack can be found (null until checked). */
  let nativeStacker = $state<app.NativeStackerInfo | null>(null);

  $effect(() => {
    void load();
    // The summary reads the library, which can be slow: the form doesn't wait
    // for it, and starting a stack checks the same things again.
    if (!nightly) {
      GetStackPlan(project.folder)
        .then((p) => (plan = p))
        .catch((e) => (planError = String(e)));
    }
    CheckGraXpert()
      .then((info) => (graxpert = info))
      .catch(() => (graxpert = null));
    CheckNativeStacker()
      .then((info) => (nativeStacker = info))
      .catch(() => (nativeStacker = null));
  });

  async function load() {
    try {
      const o = await GetStackingOptions(project.folder);
      if (nightly && o.destination && rootFolder && o.destination.startsWith(rootFolder)) {
        destSub = o.destination.slice(rootFolder.length).replace(/^[\\/]+/, "");
      }
      // A plain copy: Svelte only tracks edits to plain objects, and Wails
      // hands back a class instance (the {#if opts.…} blocks wouldn't update).
      opts = { ...o };
    } catch (e) {
      loadError = String(e);
    }
  }

  let subsTotal = $derived(sessions.reduce((n, s) => n + s.subs, 0));
  let exposureTotal = $derived(sessions.reduce((n, s) => n + s.exposure, 0));
  let destInvalid = $derived(
    !destSub.trim() || destSub.split(/[\\/]/).some((p) => p.trim() === ".."),
  );
  let validStacks = $derived(plan?.stacks.filter((s) => !s.missing) ?? []);
  let native = $derived(opts?.engine === "native");
  let nativeMissing = $derived(native && nativeStacker != null && !nativeStacker.available);
  /** The native engine stacks the lights; merging with stacks stays Siril's. */
  let nativeMerges = $derived(native && !nightly && validStacks.length > 0);
  /** What auto framing would pick, from the lights' positions. */
  let autoFraming = $derived.by(() => {
    const m = plan?.mosaic;
    if (!m) return null;
    const how = `${plural(m.pointings, "sub")} within ${m.spreadDeg.toFixed(2)}° of their centre, ${m.fieldDeg.toFixed(2)}° field`;
    return { mosaic: m.mosaic, how };
  });
  let graxpertMissing = $derived(
    !nightly &&
      !native &&
      !!opts?.backgroundExtraction &&
      opts.backgroundMethod === "graxpert" &&
      graxpert != null &&
      !graxpert.available,
  );
  /** Stacks are merged by noise too, else by their number of subs. */
  let byNoise = $derived(opts?.weighting === "noise");
  let unweighted = $derived(validStacks.filter((s) => s.stackCount <= 0).length);
  /** Standard project with nothing a stack can be made of (the backend says why). */
  let nothing = $derived(
    !nightly &&
      plan != null &&
      (plan.lights === 1 ||
        (plan.lights < 2 && validStacks.length < 2) ||
        plan.stacks.some((s) => s.missing)),
  );

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (!opts || starting) return;
    if (nightly && opts.deleteSubs && !confirmDelete) {
      error = "Tick the confirmation to delete the subs, or turn deletion off.";
      return;
    }
    starting = true;
    error = "";
    try {
      if (nightly) {
        const o = { ...opts, destination: joinPath(rootFolder, destSub.trim()) };
        await StartNightStacks(
          project.folder,
          sessions.map((s) => s.key),
          o,
        );
        markStarted(project, "nights");
      } else {
        await StartProjectStack(project.folder, opts);
        markStarted(project, "project");
      }
      onstarted();
    } catch (err) {
      error = String(err);
    } finally {
      starting = false;
    }
  }
</script>

<Modal
  title={nightly ? `Stack ${plural(sessions.length, "night")}` : `Stack “${project.name}”`}
  {onclose}
  busy={starting}
  dismissOnBackdrop={false}
  width="min(720px, 94vw)"
>
  {#if loadError}
    <p class="error" role="alert">{loadError}</p>
  {:else if !opts}
    <p class="hint">Loading…</p>
  {:else}
    <form id="stack-form" class="form" onsubmit={submit}>
      <!-- What gets stacked -->
      <div class="summary">
        {#if nightly}
          <p>
            {plural(sessions.length, "night")} · {plural(subsTotal, "sub")} · {formatTotalExposure(
              exposureTotal,
            )}
            <InfoTip
              text="Each night is stacked on its own and saved to the library. No crop, background extraction or colour calibration."
            />
          </p>
        {:else if plan}
          <p>
            {#if plan.lights >= 2}{plural(plan.lights, "light frame")}{/if}
            {#if plan.lights >= 2 && validStacks.length}
              +
            {/if}
            {#if validStacks.length}{plural(validStacks.length, "stack")}
              <InfoTip
                text={byNoise
                  ? "Merged into one: matched by the brightness of their stars and weighted by noise."
                  : "Merged into one, each weighted by how many subs went into it."}
              />{/if}
            {#if !plan.lights && !validStacks.length}Nothing to stack yet.{/if}
            {#if plan.telescope}<span class="dim">
                · {plan.telescope}{plan.filter ? ` ${plan.filter}` : ""}</span
              >{/if}
          </p>
          {#if validStacks.length}
            <ul class="weights">
              {#each validStacks as s (s.path)}
                <li>
                  <span class="mono">{s.name}</span>
                  <span class="w"
                    >{s.stackCount > 0
                      ? plural(s.stackCount, "sub")
                      : byNoise
                        ? "subs unknown"
                        : "weight unknown (1)"}</span
                  >
                </li>
              {/each}
            </ul>
            {#if unweighted && !byNoise}
              <p class="warn">
                {plural(unweighted, "stack")} without STACKCNT, counted as a single sub.
              </p>
            {/if}
          {/if}
          {#if plan.stacks.some((s) => s.missing)}
            <p class="warn">Some stacks are no longer in the library; remove them first.</p>
          {/if}
        {:else if planError}
          <p class="warn">Couldn't check what's in the project: {planError}</p>
        {:else}
          <p class="dim">Counting frames…</p>
        {/if}
      </div>

      <!-- Engine -->
      <fieldset class="group">
        <div class="engine">
          <span>Stack with</span>
          <div class="seg" role="radiogroup" aria-label="Stacking engine">
            <label class:on={native}>
              <input type="radio" name="engine" value="native" bind:group={opts.engine} />Eirin
              (GPU)
            </label>
            <label class:on={!native}>
              <input type="radio" name="engine" value="siril" bind:group={opts.engine} />Siril
            </label>
          </div>
          <InfoTip
            text={nativeMerges
              ? "Eirin's stacker is much faster. Merging with existing stacks is still done by Siril."
              : "Eirin's stacker is much faster."}
          />
        </div>
        {#if native}
          {#if nativeMissing}
            <span class="warn-text" role="alert">
              eirin-stack wasn't found ({nativeStacker?.executable}). Set it in Settings, or use
              Siril.
            </span>
          {/if}
        {/if}
      </fieldset>

      <!-- Frame filters -->
      <fieldset class="group">
        <label class="check">
          <input type="checkbox" bind:checked={opts.filterFrames} />
          <span>Frame filters</span>
          <InfoTip
            text={native
              ? "Keeps the best frames by each measure. 100% keeps them all."
              : "Keeps the best frames by each measure. 100% keeps them all. The curves are measured by Eirin's stacker; Siril's numbers differ a little."}
          />
        </label>
        {#if opts.filterFrames}
          <FrameFilters
            bind:opts
            projectFolder={project.folder}
            sessionKeys={sessions.map((s) => s.key)}
          />
        {/if}
      </fieldset>

      <!-- Weighting -->
      <fieldset class="group">
        <label class="check">
          <input
            type="checkbox"
            checked={opts.weighting !== ""}
            onchange={(e) => (opts!.weighting = e.currentTarget.checked ? "noise" : "")}
          />
          <span>Weight frames</span>
          {#if opts.weighting !== ""}
            <select bind:value={opts.weighting}>
              {#each Object.entries(WEIGHTING_LABELS) as [v, label] (v)}
                <option value={v}>{label}</option>
              {/each}
            </select>
          {/if}
        </label>
      </fieldset>

      {#if !nightly}
        <fieldset class="group">
          {#if native}
            <div class="engine">
              <span>Framing</span>
              <div class="seg" role="radiogroup" aria-label="Framing">
                <label class:on={opts.framing === ""}>
                  <input
                    type="radio"
                    name="framing"
                    value=""
                    bind:group={opts.framing}
                  />Auto{autoFraming ? (autoFraming.mosaic ? " (Mosaic)" : " (Min)") : ""}
                </label>
                <label class:on={opts.framing === "min"}>
                  <input type="radio" name="framing" value="min" bind:group={opts.framing} />Min
                </label>
                <label class:on={opts.framing === "mosaic"}>
                  <input
                    type="radio"
                    name="framing"
                    value="mosaic"
                    bind:group={opts.framing}
                  />Mosaic
                </label>
                <label class:on={opts.framing === "full"}>
                  <input type="radio" name="framing" value="full" bind:group={opts.framing} />Full
                </label>
              </div>
              <InfoTip
                text={`Min: only the area at least 90% of the frames cover.\nMosaic: one canvas holding every frame, cropped to a clean rectangle.\nFull: everything any frame covers, uncropped.\nAuto: ${autoFraming ? autoFraming.how : "Mosaic when the frames point far apart"}.`}
              />
            </div>
          {:else}
            <label class="check">
              <input type="checkbox" bind:checked={opts.restrictFraming} />
              <span>Restrict to the reference frame</span>
              <InfoTip text="Otherwise the canvas grows to cover every frame." />
            </label>
          {/if}
          <label class="check">
            <input type="checkbox" bind:checked={opts.feather} />
            <span>Feathering</span>
            {#if opts.feather}
              <label class="num inline"
                ><input
                  type="number"
                  min="5"
                  max="2000"
                  step="1"
                  bind:value={opts.featherAmount}
                /><span>px</span></label
              >
            {/if}
            <InfoTip text="Blends the edges of the frames." />
          </label>
          <label class="check">
            <input type="checkbox" bind:checked={opts.backgroundExtraction} />
            <span>Background extraction</span>
            <InfoTip
              text={native
                ? nativeMerges
                  ? "Done by Siril, on every stack before merging."
                  : "GraXpert's AI model, once on the stack. Saved as a separate _bge file."
                : "On every frame, before registration."}
            />
          </label>
          {#if opts.backgroundExtraction && native && !nativeMerges}
            <div class="bge">
              <label class="num narrow"
                >Smoothing<input
                  type="number"
                  min="0"
                  max="1"
                  step="0.05"
                  bind:value={opts.bgeSmoothing}
                /></label
              >
            </div>
          {:else if opts.backgroundExtraction && !native}
            <div class="bge">
              <div class="seg" role="radiogroup" aria-label="Background extraction method">
                <label class:on={opts.backgroundMethod !== "graxpert"}>
                  <input
                    type="radio"
                    name="bge-method"
                    value="siril"
                    bind:group={opts.backgroundMethod}
                  />Regular (Siril)
                </label>
                <label class:on={opts.backgroundMethod === "graxpert"}>
                  <input
                    type="radio"
                    name="bge-method"
                    value="graxpert"
                    bind:group={opts.backgroundMethod}
                  />GraXpert (AI)
                </label>
              </div>
              <InfoTip
                text="GraXpert runs on the CPU, once per pass on every frame: much slower. Each pass works on the previous one's result."
              />
              {#if opts.backgroundMethod === "graxpert"}
                <div class="row">
                  <label class="num narrow"
                    >Passes<input
                      type="number"
                      min="1"
                      max="4"
                      step="1"
                      bind:value={opts.graxpertPasses}
                    /></label
                  >
                  <label class="num narrow"
                    >Smoothing<input
                      type="number"
                      min="0.05"
                      max="1"
                      step="0.05"
                      bind:value={opts.graxpertSmoothing}
                    /></label
                  >
                </div>
                {#if graxpertMissing}
                  <span class="warn-text" role="alert">
                    GraXpert wasn't found ({graxpert?.executable}). Set it in Settings.
                  </span>
                {/if}
              {/if}
            </div>
          {/if}
        </fieldset>

        <fieldset class="group">
          <label class="check">
            <input type="checkbox" bind:checked={opts.spcc} />
            <span>Colour calibration (SPCC)</span>
            <InfoTip text="Saved as a second file; the plain stack is kept." />
          </label>
          {#if opts.spcc}
            <div class="row">
              <label class="sel"
                >Telescope
                <select bind:value={opts.telescope}>
                  <option value="auto">Auto{plan?.telescope ? ` (${plan.telescope})` : ""}</option>
                  {#each MODELS as m (m)}<option value={m}>Seestar {m}</option>{/each}
                </select>
              </label>
              <label class="sel"
                >Filter
                <select bind:value={opts.spccFilter}>
                  <option value="auto">Auto{plan?.filter ? ` (${plan.filter})` : ""}</option>
                  <option value="broadband">No filter (broadband)</option>
                  <option value="lp">LP (light pollution)</option>
                </select>
              </label>
            </div>
          {/if}
        </fieldset>
      {/if}

      <fieldset class="group">
        <label class="check">
          <input type="checkbox" bind:checked={opts.cleanUp} />
          <span>Clean up intermediate files</span>
          <InfoTip
            text={native
              ? "Deletes the stacker's work folder."
              : "Deletes the work files, which take several times the size of the subs."}
          />
        </label>
      </fieldset>

      {#if nightly}
        <fieldset class="group">
          <label class="field"
            >Save the stacks to (inside the library)
            <input type="text" bind:value={destSub} spellcheck="false" />
            <span class="hint mono">{joinPath(rootFolder, destSub)}</span>
          </label>
          <label class="check danger-opt">
            <input
              type="checkbox"
              bind:checked={opts.deleteSubs}
              onchange={() => (confirmDelete = false)}
            />
            <span>Delete the subs after stacking</span>
          </label>
          {#if opts.deleteSubs}
            <div class="danger-box">
              <p>
                Each night's subs are deleted from the library once its stack is saved, even those
                the frame filters left out.
                <InfoTip
                  text="A night keeps its subs if it fails, if more of them than the filters leave out are missing from the stack, or if another project uses them. Deleted subs aren't imported again from the Seestar."
                />
              </p>
              <label class="check">
                <input type="checkbox" bind:checked={confirmDelete} />
                <span>Yes, delete {plural(subsTotal, "sub")} once their nights are stacked</span>
              </label>
            </div>
          {/if}
        </fieldset>
      {/if}

      {#if error}<p class="error" role="alert">{error}</p>{/if}
    </form>
  {/if}

  {#snippet actions()}
    <button type="button" class="btn-ghost" disabled={starting} onclick={onclose}>Cancel</button>
    <button
      type="submit"
      form="stack-form"
      class={nightly && opts?.deleteSubs ? "btn-danger" : "btn-primary"}
      disabled={!opts ||
        starting ||
        nothing ||
        graxpertMissing ||
        nativeMissing ||
        (nightly && (destInvalid || sessions.length === 0 || (opts.deleteSubs && !confirmDelete)))}
    >
      {starting
        ? "Starting…"
        : nightly
          ? opts?.deleteSubs
            ? "Stack and delete subs"
            : `Stack ${plural(sessions.length, "night")}`
          : "Stack"}
    </button>
  {/snippet}
</Modal>

<style>
  /* Scrolls inside the dialog when the window is short; the buttons stay put. */
  .form {
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-height: 0;
    overflow-y: auto;
  }
  .form > * {
    flex-shrink: 0;
  }
  .engine {
    display: flex;
    align-items: center;
    gap: 10px;
    font-size: var(--fs-sm);
  }
  .summary p {
    margin: 0 0 4px;
    font-size: var(--fs-sm);
    color: var(--text-primary);
    line-height: 1.45;
  }
  .dim {
    color: var(--text-secondary);
  }
  .weights {
    margin: 2px 0 4px;
    padding-left: 18px;
    font-size: var(--fs-sm);
    max-height: 140px;
    overflow: auto;
  }
  .weights li {
    display: flex;
    gap: 10px;
    justify-content: space-between;
  }
  .weights .w {
    color: var(--accent);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .mono {
    font-family: monospace;
    word-break: break-all;
  }
  .warn {
    color: var(--warning, #d9a441) !important;
  }
  .group {
    border: 1px solid var(--border);
    border-radius: 4px;
    padding: 8px 10px;
    margin: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .check {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    font-size: var(--fs-md);
    color: var(--text-primary);
    cursor: pointer;
  }
  .check input[type="checkbox"] {
    accent-color: var(--accent);
    cursor: pointer;
  }
  .hint {
    font-size: var(--fs-xs);
    color: var(--text-secondary);
  }
  .num {
    display: flex;
    flex-direction: column;
    gap: 3px;
    font-size: var(--fs-xs);
    color: var(--text-secondary);
    position: relative;
  }
  .num.narrow {
    width: 110px;
  }
  .bge {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding-left: 24px;
  }
  .seg {
    display: inline-flex;
    align-self: flex-start;
    border: 1px solid var(--border);
    border-radius: 4px;
    overflow: hidden;
  }
  .seg label {
    padding: 4px 12px;
    font-size: var(--fs-sm);
    color: var(--text-secondary);
    cursor: pointer;
    user-select: none;
  }
  .seg label + label {
    border-left: 1px solid var(--border);
  }
  .seg label.on {
    background: var(--accent);
    color: var(--bg-base);
  }
  .seg input {
    position: absolute;
    opacity: 0;
    pointer-events: none;
  }
  .seg label:has(input:focus-visible) {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }
  .warn-text {
    font-size: var(--fs-xs);
    color: var(--warning, #d9a441);
  }
  .num.inline {
    flex-direction: row;
    align-items: center;
    gap: 4px;
  }
  .num span {
    position: absolute;
    right: 8px;
    bottom: 6px;
    font-size: var(--fs-xs);
    color: var(--text-secondary);
  }
  .num.inline span {
    position: static;
  }
  input[type="number"],
  input[type="text"],
  select {
    background: var(--bg-base);
    border: 1px solid var(--border);
    border-radius: 4px;
    color: var(--text-primary);
    font-size: var(--fs-md);
    padding: 4px 6px;
    outline: none;
  }
  input[type="number"] {
    width: 100%;
    padding-right: 22px;
  }
  .num.inline input {
    width: 80px;
    padding-right: 6px;
  }
  input:focus,
  select:focus {
    border-color: var(--accent);
  }
  .row {
    display: flex;
    gap: 12px;
    flex-wrap: wrap;
  }
  .sel,
  .field {
    display: flex;
    flex-direction: column;
    gap: 3px;
    font-size: var(--fs-sm);
    color: var(--text-secondary);
  }
  .danger-opt span {
    color: var(--danger);
  }
  .danger-box {
    border-left: 3px solid var(--danger);
    padding: 4px 0 4px 10px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .danger-box p {
    margin: 0;
    font-size: var(--fs-sm);
    color: var(--text-secondary);
    line-height: 1.45;
  }
  .error {
    margin: 0;
    font-size: var(--fs-sm);
    color: var(--danger);
    word-break: break-word;
  }
</style>
