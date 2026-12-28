<script lang="ts">
  import { untrack } from "svelte";
  import { SvelteSet } from "svelte/reactivity";
  import {
    AddFramesToProject,
    CancelProjectCheck,
    GetProjectCheck,
    HardDeleteFile,
    KeepProjectFrames,
    RejectFile,
    StartProjectCheck,
    UnkeepProjectFrames,
    UnrejectFile,
    ListProjects,
    GetProjectLibraryFrames,
    GetProjectOutputFiles,
    GetNightSessions,
    GetStackQueue,
    RemoveFramesFromProject,
    OpenFolder,
  } from "$app";
  import { Events } from "@wailsio/runtime";
  import type * as app from "$models/app";
  import { ui } from "../lib/uiState.svelte";
  import { attempt, toast } from "../lib/toast.svelte";
  import { describeAddResult, type ProjectFrameType } from "../lib/projects/frames";
  import { plural } from "../lib/utils";
  import ProjectSidebar from "./projects/ProjectSidebar.svelte";
  import ProjectHeader from "./projects/ProjectHeader.svelte";
  import ProjectFrames from "./projects/ProjectFrames.svelte";
  import ProjectOutputs from "./projects/ProjectOutputs.svelte";
  import CreateProjectModal from "./projects/CreateProjectModal.svelte";
  import RemoveProjectModal from "./projects/RemoveProjectModal.svelte";
  import AddFramesModal from "./projects/AddFramesModal.svelte";
  import SaveOutputsModal from "./projects/SaveOutputsModal.svelte";
  import FrameContextMenu, { type FrameMenuTarget } from "./projects/FrameContextMenu.svelte";
  import NightSessions from "./projects/NightSessions.svelte";
  import StackForm from "./projects/StackForm.svelte";
  import StackProgress from "./projects/StackProgress.svelte";
  import StackQueue from "./projects/StackQueue.svelte";
  import ProjectCheck from "./projects/ProjectCheck.svelte";
  import BlinkModal from "./BlinkModal.svelte";
  import { checkState, ensureCheckListener, isChecking } from "../lib/projects/check.svelte";
  import {
    ensureStackingListener,
    isRunning,
    stackingState,
  } from "../lib/projects/stacking.svelte";

  interface Props {
    rootFolder: string;
    projectsFolder: string;
    /** True while this view's tab is visible. */
    active?: boolean;
    /** Request a library (re)scan/index. */
    onscan?: () => void;
    /** Siril CLI is available. */
    sirilAvailable?: boolean;
    /** Switches to the Library focused on this frame. */
    onopeninlibrary?: (nasPath: string) => void;
    /** Library files were rejected, restored or deleted from here. */
    onlibrarychanged?: () => void;
  }

  let {
    rootFolder,
    projectsFolder,
    active = true,
    onscan,
    sirilAvailable = false,
    onopeninlibrary,
    onlibrarychanged,
  }: Props = $props();

  // ── Project list ──────────────────────────────────────────────────────────
  let projects = $state<app.Project[]>([]);
  let loadingProjects = $state(false);
  let projectsError = $state("");
  let selected = $state<app.Project | null>(null);

  /** Project to select once the list (re)loads — set by selectProjectById. */
  let pendingSelectId: number | null = null;
  let loadPromise: Promise<void> | null = null;

  function loadProjects(): Promise<void> {
    if (loadPromise) return loadPromise;
    loadPromise = (async () => {
      loadingProjects = true;
      projectsError = "";
      try {
        const list = (await ListProjects()) ?? [];
        projects = list;
        const wantId = pendingSelectId ?? selected?.id ?? ui.lastProjectId;
        const p = wantId != null ? list.find((x) => x.id === wantId) : undefined;
        if (p) {
          if (pendingSelectId === p.id) pendingSelectId = null;
          if (p.id !== selected?.id) void selectProject(p);
          else selected = p;
        } else if (selected) {
          clearSelection();
        }
      } catch (e) {
        projectsError = String(e);
      } finally {
        loadingProjects = false;
        loadPromise = null;
      }
    })();
    return loadPromise;
  }

  // Load on mount, and again if the projects folder setting changes.
  $effect(() => {
    void projectsFolder;
    untrack(() => void loadProjects());
  });

  // An agent created, changed or deleted projects, or the queue.
  $effect(() => {
    return Events.On("projects:updated", () => {
      void loadProjects();
      void loadQueue();
      void reloadFrames();
    });
  });

  /** Selects a project by id, (re)loading the list first if it isn't known yet. */
  export function selectProjectById(id: number): void {
    const p = projects.find((x) => x.id === id);
    if (p) {
      pendingSelectId = null;
      void selectProject(p);
      return;
    }
    pendingSelectId = id;
    void (async () => {
      if (loadPromise) await loadPromise;
      if (pendingSelectId !== id) return;
      await loadProjects();
      if (pendingSelectId === id) pendingSelectId = null; // unknown id: give up quietly
    })();
  }

  // ── Stack queue ───────────────────────────────────────────────────────────
  let queueOpen = $state(false);
  let queue = $state<app.StackQueue | null>(null);
  let queueLoading = $state(false);
  let queueError = $state("");
  let queueReq = 0;

  async function loadQueue(): Promise<void> {
    const req = ++queueReq;
    queueLoading = true;
    try {
      const q = await GetStackQueue();
      if (req !== queueReq) return;
      queue = q;
      queueError = "";
    } catch (e) {
      if (req !== queueReq) return;
      queueError = String(e);
    } finally {
      if (req === queueReq) queueLoading = false;
    }
  }

  // Load on mount, and again if the library root changes.
  $effect(() => {
    void rootFolder;
    untrack(() => void loadQueue());
  });

  function openQueue() {
    queueOpen = true;
    frameMenu = null;
    void loadQueue();
  }

  function onQueueCreated(made: app.Project[]) {
    const ids = new Set(made.map((p) => p.id));
    projects = [...made, ...projects.filter((p) => !ids.has(p.id))];
  }

  // ── Selected project's frames ─────────────────────────────────────────────
  let frames = $state<app.LibraryFrame[]>([]);
  let framesLoading = $state(false);
  let framesError = $state("");
  let framesReq = 0;

  function selectProject(p: app.Project): Promise<void> {
    if (selected?.id !== p.id) {
      frames = [];
      framesError = "";
    }
    if (selected?.id !== p.id) {
      sessions = [];
      sessionsError = "";
      check = null;
    }
    selected = p;
    queueOpen = false;
    frameMenu = null;
    ui.lastProjectId = p.id;
    void reloadSessions();
    void reloadCheck();
    return reloadFrames();
  }

  function clearSelection() {
    framesReq++;
    sessionsReq++;
    checkReq++;
    check = null;
    selected = null;
    sessions = [];
    frames = [];
    framesError = "";
    framesLoading = false;
  }

  /** Reloads the selected project's frames; responses for a previous selection are dropped. */
  async function reloadFrames(): Promise<void> {
    const proj = selected;
    if (!proj) return;
    const req = ++framesReq;
    framesLoading = true;
    framesError = "";
    try {
      const list = await GetProjectLibraryFrames(proj.folder);
      if (req !== framesReq) return;
      frames = list ?? [];
    } catch (e) {
      if (req !== framesReq) return;
      framesError = String(e);
    } finally {
      if (req === framesReq) framesLoading = false;
    }
  }

  let projectFramePaths = $derived(new Set(frames.map((f) => f.nasPath)));

  // ── Nightly projects: sessions ────────────────────────────────────────────
  let sessions = $state<app.NightSession[]>([]);
  let sessionsLoading = $state(false);
  let sessionsError = $state("");
  let sessionsReq = 0;

  async function reloadSessions(): Promise<void> {
    const proj = selected;
    if (!proj || proj.kind !== "nightly") return;
    const req = ++sessionsReq;
    sessionsLoading = true;
    sessionsError = "";
    try {
      const list = await GetNightSessions(proj.folder);
      if (req !== sessionsReq) return;
      sessions = list ?? [];
    } catch (e) {
      if (req !== sessionsReq) return;
      sessionsError = String(e);
    } finally {
      if (req === sessionsReq) sessionsLoading = false;
    }
  }

  // ── Frame check ───────────────────────────────────────────────────────────
  // Siril analyzes the project's lights (on its own when lights are added)
  // and the ones that look bad can be reviewed in Blink, with the reasons.
  ensureCheckListener();
  let check = $state<app.ProjectCheck | null>(null);
  let checkReq = 0;

  async function reloadCheck(): Promise<void> {
    const proj = selected;
    if (!proj) return;
    const req = ++checkReq;
    try {
      const c = await GetProjectCheck(proj.folder);
      if (req === checkReq) check = c;
    } catch {
      /* the banner just stays as it was; frames show their own errors */
    }
  }

  /** Live progress of the selected project's check (events beat the last reload). */
  let checkProgress = $derived(
    selected ? (checkState.progress[selected.folder] ?? check?.progress ?? null) : null,
  );

  // Reload as frames get analyzed (every few, so suspects show up early) and at the end.
  let lastCheckDone = -1;
  let lastCheckPhase = "";
  $effect(() => {
    const p = checkProgress;
    if (!p || !selected || p.projectFolder !== selected.folder) return;
    const phaseChanged = p.phase !== lastCheckPhase;
    const stepped = isChecking(p) && p.done !== lastCheckDone && p.done % 10 === 0;
    lastCheckPhase = p.phase;
    lastCheckDone = p.done;
    if ((phaseChanged && !isChecking(p)) || stepped) untrack(() => void reloadCheck());
  });

  function startCheck() {
    const proj = selected;
    if (!proj) return;
    void attempt(() => StartProjectCheck(proj.folder), "Couldn't start the frame check");
  }

  function cancelCheck() {
    if (selected) void CancelProjectCheck(selected.folder);
  }

  // Review: Blink over the suspects, with their reasons. Reject marks the frame
  // rejected in the library and takes it out of the project; Keep stops
  // suggesting it here. Both can be undone while the review is open.
  let review = $state<{
    folder: string;
    frames: app.LibraryFrame[];
    notes: Record<string, string[]>;
  } | null>(null);
  const reviewKept = new SvelteSet<string>();
  /** A frame was rejected, restored or deleted during the review. */
  let reviewTouchedLibrary = false;

  function openReview() {
    if (!selected || !check?.suspects.length) return;
    reviewKept.clear();
    reviewTouchedLibrary = false;
    review = {
      folder: selected.folder,
      frames: check.suspects.map((s) => s.frame),
      notes: Object.fromEntries(
        check.suspects.map((s) => [s.frame.nasPath, s.issues.map((i) => i.text)]),
      ),
    };
  }

  function closeReview() {
    review = null;
    if (reviewTouchedLibrary) onlibrarychanged?.();
    void reloadFrames();
    void reloadSessions();
    void reloadCheck();
  }

  function setReviewRejected(path: string, rejected: boolean) {
    if (!review) return;
    review.frames = review.frames.map((f) =>
      f.nasPath === path ? { ...f, isRejected: rejected } : f,
    );
  }

  async function reviewReject(path: string) {
    const r = review;
    if (!r) return;
    setReviewRejected(path, true);
    const ok = await attempt(async () => {
      await RejectFile(path);
      await RemoveFramesFromProject(r.folder, [path]);
      return true;
    }, "Couldn't reject the frame");
    if (!ok) setReviewRejected(path, false);
    reviewTouchedLibrary = true;
  }

  async function reviewRestore(path: string) {
    const r = review;
    if (!r) return;
    setReviewRejected(path, false);
    const ok = await attempt(async () => {
      await UnrejectFile(path);
      await AddFramesToProject(r.folder, [path], "symlink");
      return true;
    }, "Couldn't restore the frame");
    if (!ok) setReviewRejected(path, true);
    reviewTouchedLibrary = true;
  }

  async function reviewKeep(path: string) {
    const r = review;
    if (!r) return;
    const keep = !reviewKept.has(path);
    if (keep) reviewKept.add(path);
    else reviewKept.delete(path);
    const ok = await attempt(async () => {
      await (keep ? KeepProjectFrames(r.folder, [path]) : UnkeepProjectFrames(r.folder, [path]));
      return true;
    }, "Couldn't save the choice");
    if (!ok) {
      if (keep) reviewKept.delete(path);
      else reviewKept.add(path);
    }
  }

  async function reviewDelete(path: string) {
    const r = review;
    if (!r) return;
    const ok = await attempt(async () => {
      await RemoveFramesFromProject(r.folder, [path]);
      await HardDeleteFile(path);
      return true;
    }, "Couldn't delete the frame");
    if (!ok || !review) return;
    reviewTouchedLibrary = true;
    review.frames = review.frames.filter((f) => f.nasPath !== path);
    toast.success("Deleted the frame from disk");
    if (review.frames.length === 0) closeReview();
  }

  // ── Stacking ──────────────────────────────────────────────────────────────
  ensureStackingListener();
  let showStackForm = $state(false);
  let stackSessions = $state<app.NightSession[]>([]);
  let stackStatus = $derived(stackingState.status);
  let stackBusy = $derived(isRunning(stackStatus));
  /** The job's status, when it belongs to the selected project and isn't dismissed. */
  let projectStack = $derived(
    stackStatus &&
      selected &&
      stackStatus.projectFolder === selected.folder &&
      !stackingState.dismissed
      ? stackStatus
      : null,
  );

  // Refresh frames and nights as nights finish (subs may be deleted) and at the end.
  let lastResults = -1;
  let lastPhase = "";
  $effect(() => {
    const s = stackStatus;
    if (!s || !selected || s.projectFolder !== selected.folder) return;
    const n = s.results.length;
    if (n !== lastResults || s.phase !== lastPhase) {
      const changed = lastResults !== -1 || lastPhase !== "";
      lastResults = n;
      lastPhase = s.phase;
      if (changed) {
        untrack(() => {
          void reloadSessions();
          void reloadFrames();
        });
      }
    }
  });

  $effect(() => {
    return Events.On("library:updated", () => {
      if (active !== false) {
        void reloadSessions();
        void loadQueue();
        void reloadCheck();
      }
    });
  });

  function openStackForm(chosen: app.NightSession[] = []) {
    stackSessions = chosen;
    showStackForm = true;
  }

  async function removeFrames(paths: string[]) {
    const proj = selected;
    if (!proj) return;
    try {
      await RemoveFramesFromProject(proj.folder, paths);
      toast.success(`Removed ${plural(paths.length, "frame")} from the project`);
    } catch (e) {
      toast.error(`Couldn't remove frames: ${String(e)}`);
      throw e;
    } finally {
      if (selected?.id === proj.id) {
        void reloadCheck();
        await reloadFrames();
      }
    }
  }

  let frameMenu = $state<FrameMenuTarget | null>(null);

  // ── Outputs (polled while visible) ────────────────────────────────────────
  let outputs = $state<app.ProjectOutputFile[]>([]);
  let outputsLoaded = $state(false);
  let outputsError = $state("");
  let outputsFolder = "";

  $effect(() => {
    const folder = selected?.folder ?? "";
    const visible = active !== false;
    if (folder !== outputsFolder) {
      outputsFolder = folder;
      outputs = [];
      outputsLoaded = false;
      outputsError = "";
    }
    if (!folder || !visible) return;
    let cancelled = false;
    const poll = async () => {
      try {
        const files = await GetProjectOutputFiles(folder);
        if (cancelled) return;
        outputs = files ?? [];
        outputsError = "";
      } catch (e) {
        if (cancelled) return;
        outputsError = String(e);
      } finally {
        if (!cancelled) outputsLoaded = true;
      }
    };
    void poll();
    const id = setInterval(poll, 3000);
    return () => {
      cancelled = true;
      clearInterval(id);
    };
  });

  // ── Modals ────────────────────────────────────────────────────────────────
  let showCreate = $state(false);
  let removeTarget = $state<app.Project | null>(null);
  let pickerType = $state<ProjectFrameType | null>(null);
  let showSave = $state(false);

  function onCreated(p: app.Project) {
    showCreate = false;
    projects = [p, ...projects.filter((x) => x.id !== p.id)];
    void selectProject(p);
    toast.success(`Created project “${p.name}”`);
  }

  function onRemoved(p: app.Project, folderDeleted: boolean, markedDone: boolean) {
    removeTarget = null;
    projects = projects.filter((x) => x.id !== p.id);
    if (selected?.id === p.id) clearSelection();
    if (ui.lastProjectId === p.id) ui.lastProjectId = null;
    void loadQueue();
    const queueNote = markedDone ? " Marked done in the stack queue." : "";
    if (folderDeleted) {
      toast.success(`Deleted project “${p.name}” and its folder.${queueNote}`);
    } else {
      toast.success(`Removed “${p.name}” from the list. Its folder is still on disk.${queueNote}`, {
        action: { label: "Open folder", run: () => OpenFolder(p.folder) },
        timeout: 8000,
      });
    }
  }

  function onAdded(result: app.AddFramesResult) {
    pickerType = null;
    const msg = describeAddResult(result);
    if (result.added > 0) toast.success(msg);
    else toast.info(msg);
    void reloadFrames();
    void reloadSessions();
    void reloadCheck();
  }
</script>

<div class="projects-layout">
  <ProjectSidebar
    {projects}
    selectedId={queueOpen ? null : (selected?.id ?? null)}
    loading={loadingProjects}
    error={projectsError}
    {projectsFolder}
    onselect={(p) => void selectProject(p)}
    oncreate={() => (showCreate = true)}
    onretry={() => void loadProjects()}
    {sirilAvailable}
    onremove={(p) => (removeTarget = p)}
    queueCount={queue?.entries.length ?? null}
    queueActive={queueOpen}
    onqueue={openQueue}
    stackingFolder={stackBusy ? (stackStatus?.projectFolder ?? null) : null}
  />

  <main class="project-detail">
    {#if queueOpen}
      <div class="detail-body">
        <StackQueue
          {queue}
          loading={queueLoading}
          error={queueError}
          {rootFolder}
          {projectsFolder}
          onretry={() => void loadQueue()}
          onchanged={() => void loadQueue()}
          oncreated={onQueueCreated}
          onopenproject={(id) => selectProjectById(id)}
        />
      </div>
    {:else if !selected}
      <div class="empty-detail">
        <div class="empty-icon" aria-hidden="true">◫</div>
        {#if !projectsFolder}
          <p class="empty-title">No Projects folder</p>
          <p class="empty-sub">Choose where Siril projects are created in Settings.</p>
        {:else}
          <p class="empty-title">Select a project</p>
          <p class="empty-sub">Choose a project from the list, or create a new one.</p>
          <button class="btn-secondary" onclick={() => (showCreate = true)}>New project…</button>
        {/if}
      </div>
    {:else}
      <ProjectHeader
        project={selected}
        {sirilAvailable}
        {stackBusy}
        onremove={() => (removeTarget = selected)}
        onstack={() => openStackForm()}
      />

      <!-- The one scroll area for the project: frames, then outputs. -->
      <div class="detail-body">
        {#if projectStack}
          <StackProgress status={projectStack} {sirilAvailable} />
        {/if}
        <ProjectCheck
          {check}
          progress={checkProgress}
          {sirilAvailable}
          onstart={startCheck}
          oncancel={cancelCheck}
          onreview={openReview}
        />
        {#if selected.kind === "nightly"}
          <NightSessions
            projectId={selected.id}
            {sessions}
            loading={sessionsLoading}
            error={sessionsError}
            {sirilAvailable}
            busy={stackBusy}
            onretry={() => void reloadSessions()}
            onadd={() => (pickerType = "light")}
            onstack={(chosen) => openStackForm(chosen)}
          />
        {/if}
        <ProjectFrames
          projectId={selected.id}
          kind={selected.kind}
          {frames}
          loading={framesLoading}
          error={framesError}
          onretry={() => void reloadFrames()}
          onadd={(t) => (pickerType = t)}
          onremove={removeFrames}
          onframecontextmenu={(e, frame, paths) =>
            (frameMenu = { x: e.clientX, y: e.clientY, frame, paths })}
        />
        {#if selected.kind !== "nightly"}
          <ProjectOutputs
            folder={selected.folder}
            files={outputs}
            loaded={outputsLoaded}
            error={outputsError}
            onsave={() => (showSave = true)}
            {sirilAvailable}
          />
        {/if}
      </div>
    {/if}
  </main>
</div>

{#if showCreate}
  <CreateProjectModal {projectsFolder} onclose={() => (showCreate = false)} oncreated={onCreated} />
{/if}

{#if removeTarget}
  <RemoveProjectModal
    project={removeTarget}
    onclose={() => (removeTarget = null)}
    onremoved={onRemoved}
  />
{/if}

{#if pickerType && selected}
  <AddFramesModal
    {rootFolder}
    project={selected}
    {projectFramePaths}
    initialType={pickerType}
    onclose={() => (pickerType = null)}
    onadded={onAdded}
    {onscan}
  />
{/if}

{#if selected}
  <FrameContextMenu
    target={frameMenu}
    project={selected}
    {sirilAvailable}
    onclose={() => (frameMenu = null)}
    onremove={removeFrames}
    ondeleted={() => void reloadFrames()}
    {onopeninlibrary}
  />
{/if}

{#if showStackForm && selected}
  <StackForm
    project={selected}
    {rootFolder}
    sessions={stackSessions}
    onclose={() => (showStackForm = false)}
    onstarted={() => (showStackForm = false)}
  />
{/if}

{#if review && review.frames.length > 0}
  <BlinkModal
    frames={review.frames}
    title="Frames that look bad — {review.frames.length}"
    notes={review.notes}
    rejectHint="Reject it in the library and remove it from this project"
    kept={reviewKept}
    onclose={closeReview}
    onreject={(p) => void reviewReject(p)}
    onrestore={(p) => void reviewRestore(p)}
    onkeep={(p) => void reviewKeep(p)}
    onharddelete={(p) => void reviewDelete(p)}
  />
{/if}

{#if showSave && selected}
  <SaveOutputsModal
    {rootFolder}
    project={selected}
    files={outputs}
    onclose={() => (showSave = false)}
  />
{/if}

<style>
  .projects-layout {
    flex: 1;
    display: flex;
    overflow: hidden;
    min-height: 0;
  }

  .project-detail {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
    background: var(--bg-base);
  }

  .detail-body {
    flex: 1;
    min-height: 0;
    overflow: auto;
  }
  .detail-body::-webkit-scrollbar {
    width: 8px;
    height: 8px;
  }
  .detail-body::-webkit-scrollbar-thumb {
    background: var(--border-accent);
    border-radius: 4px;
  }

  .empty-detail {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 8px;
  }
  .empty-icon {
    font-size: 3rem;
    color: var(--accent);
    margin-bottom: 8px;
  }
  .empty-title {
    font-size: var(--fs-lg);
    font-weight: 500;
    color: var(--text-primary);
    margin: 0;
  }
  .empty-sub {
    font-size: var(--fs-md);
    color: var(--text-secondary);
    margin: 0 0 8px;
  }
</style>
