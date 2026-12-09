import {
  assistantElementSource,
  useAssistantElements,
} from "@platform/assistantElements";
import { WorkshopSearch } from "@shared/ui/WorkshopAppChrome";
import { useTransferProgress } from "@platform/api/useTransferProgress";
import { TransferFeedback } from "@shared/ui/TransferFeedback";
import { LoadingState } from "@shared/ui/LoadingState";
import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useRef,
  useState,
} from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { BookOpen } from "lucide-react";
import { useAccountId } from "@platform/auth/AccountAccess";
import { CustomSelect } from "@shared/ui/CustomSelect";
import { TextInputDialog } from "@shared/ui/TextInputDialog";
import { ConfirmDialog } from "@shared/ui/ConfirmDialog";
import { KnowledgeSidebar } from "./KnowledgeSidebar";
import type { ReactNode } from "react";
import { PublicationDialog } from "./community/PublicationDialog";
import { KnowledgeSections, type KnowledgeSection } from "./KnowledgeSections";
import { useAccountPermission } from "@platform/auth/AccountAccess";
import { NoteReaderPane } from "./NoteReaderPane";
import { useDocumentChrome } from "./document-layout/useDocumentChrome";
import { ProjectLibraryCard } from "@shared/ui/project-library/ProjectLibraryCard";
import {
  deleteNote,
  downloadBackup,
  getNote,
  restoreNote,
  uploadImage,
  type KnowledgeBase,
  type Note,
} from "./api";
import {
  createKnowledge,
  createDocument,
  getDirectory,
  listKnowledge,
  moveEntry,
  restoreKnowledge,
  trashKnowledge,
  updateKnowledge,
} from "./knowledgeApi";
import { KnowledgeTree } from "./KnowledgeTree";
import { KnowledgeCover } from "./KnowledgeCover";
import { KnowledgeLibraryCard } from "./KnowledgeLibraryCard";
import { KnowledgeDocumentResults } from "./KnowledgeDocumentResults";
import { DeleteDocumentDialog } from "./DeleteDocumentDialog";
import { KnowledgeTopbar } from "./KnowledgeTopbar";
import { ArticleSyncPanel } from "./external-sync/ArticleSyncPanel";
import { DiscoveryPanel } from "./knowledge-tools/DiscoveryPanel";
import { TemplateDialog } from "./knowledge-tools/TemplateDialog";
import { CopyDialog } from "./knowledge-tools/CopyDialog";
import { DocumentRelations } from "./knowledge-tools/DocumentRelations";
import { useNoteResults } from "./useNoteResults";
import { thoughtKeys } from "./queryKeys";
import { download } from "./download";
import { useDrawerFocus } from "@shared/ui/useDrawerFocus";
import type { NavigationGuard } from "./NoteEditorPane";
import type { NoteEditorChrome } from "./noteEditorChrome";
import type { NoteSummary } from "./api";
import "./thought-workshop.css";
import "./writing-layout.css";
import "./knowledge.css";
const TableEditor = lazy(() =>
  import("./multitable/TableEditor").then((m) => ({ default: m.TableEditor })),
);
const NoteEditorPane = lazy(() =>
  import("./NoteEditorPane").then((m) => ({ default: m.NoteEditorPane })),
);

type Input = {
  title: string;
  initial?: string;
  apply: (value: string) => Promise<unknown>;
};
export function ThoughtWorkshopPage({
  page,
  projectId,
  noteId,
  onNavigate,
  onBack,
  registerNavigationGuard,
  onNavigateSection,
  utilityBar,
}: {
  page: string;
  projectId?: string;
  noteId?: string;
  onNavigate: (project?: string, document?: string, replace?: boolean) => void;
  onBack: () => void;
  registerNavigationGuard: NavigationGuard;
  onOpenOfficial: (libraryId: string) => void;
  onNavigateSection?: (section: KnowledgeSection) => void;
  utilityBar?: ReactNode;
}) {
  const { run: runTransfer, progress: activeTransferProgress } =
    useTransferProgress();

  const documentUI = useDocumentChrome();
  const canPublish = useAccountPermission("content.write");
  const canSync = useAccountPermission("configuration.manage");
  const [syncOpen, setSyncOpen] = useState(false);
  const [publishing, setPublishing] = useState(false),
    [reading, setReading] = useState(false);
  const client = useQueryClient();
  const accountId = useAccountId();
  const [discovery, setDiscovery] = useState(false),
    [templatesOpen, setTemplatesOpen] = useState(false);
  const [copySource, setCopySource] = useState<NoteSummary | null>(null);
  const [query, setQuery] = useState("");
  const [trash, setTrash] = useState(false);
  const [view, setView] = useState("all");
  const [browsing, setBrowsing] = useState(false);
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const operationQueue = useRef<Promise<void>>(Promise.resolve());
  const pendingOperations = useRef(0);
  const [input, setInput] = useState<Input | null>(null);
  const [confirm, setConfirm] = useState<{
    title: string;
    description: string;
    apply: () => Promise<unknown>;
  } | null>(null);
  const [moving, setMoving] = useState<NoteSummary | null>(null);
  const [moveParent, setMoveParent] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<NoteSummary | null>(null);
  const [drawer, setDrawer] = useState(false);
  const [coverProject, setCoverProject] = useState<KnowledgeBase | null>(null);
  const [noteChrome, setNoteChrome] = useState<NoteEditorChrome | null>(null);
  const onNoteChromeChange = useCallback((chrome: NoteEditorChrome | null) => {
    setNoteChrome(chrome);
  }, []);
  const editorGuard = useRef<Parameters<NavigationGuard>[0]>(null);
  const registerEditorGuard = useCallback<NavigationGuard>(
    (guard) => {
      editorGuard.current = guard;
      registerNavigationGuard(guard);
    },
    [registerNavigationGuard],
  );
  const coverInput = useRef<HTMLInputElement>(null);
  const importInput = useRef<HTMLInputElement>(null);
  const [hubImport, setHubImport] = useState(new URLSearchParams(location.search).get('import') === 'desktop' || sessionStorage.getItem('fpl-import-backup') === '1');
  useEffect(() => {
    const show = () => setHubImport(true);
    window.addEventListener('fpl:import-backup', show);
    return () => window.removeEventListener('fpl:import-backup', show);
  }, []);
  const focus = useDrawerFocus(() => setDrawer(false), drawer);
  const projects = useQuery({
    retry: false,
    queryKey: thoughtKeys.projects(projectId ? "" : query, trash),
    queryFn: ({ signal }) =>
      listKnowledge(projectId ? "" : query, trash, signal),
    refetchOnMount: "always",
    refetchOnWindowFocus: true,
  });
  const directory = useQuery({
    retry: false,
    queryKey: thoughtKeys.directory(projectId || ""),
    queryFn: ({ signal }) => getDirectory(projectId!, signal),
    enabled: !!projectId,
  });
  const project = directory.data?.knowledge_base;
  const currentId = noteId || project?.home_note_id;
  const note = useQuery({
    retry: false,
    queryKey: thoughtKeys.note(currentId || ""),
    queryFn: ({ signal }) => getNote(currentId!, signal),
    enabled: !!currentId,
  });
  const filtered = useNoteResults(projectId, query, view, browsing);
  useEffect(() => {
    setQuery("");
    setView("all");
    setBrowsing(false);
    setDrawer(false);
    setReading(false);
    setTrash(false);
  }, [projectId, noteId]);
  useEffect(() => {
    if (page === "thought-workshop-legacy" && note.data)
      onNavigate(
        note.data.knowledge_base_id,
        note.data.is_home ? undefined : note.data.id,
        true,
      );
  }, [page, note.data, onNavigate]);
  const refresh = () => client.invalidateQueries({ queryKey: thoughtKeys.all });
  const run = (work: () => Promise<unknown>) => {
    pendingOperations.current += 1;
    setBusy(true);
    const next = operationQueue.current.then(async () => {
      setNotice("");
      try {
        await work();
        await refresh();
      } catch (e) {
        setNotice(e instanceof Error ? e.message : "操作失败，请重试");
        await refresh();
      } finally {
        pendingOperations.current -= 1;
        setBusy(pendingOperations.current > 0);
      }
    });
    operationQueue.current = next;
    return next;
  };
  const navigateResource = (href: string) =>
    guarded(() => {
      setDiscovery(false);
      window.history.pushState({}, "", href);
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
  const guarded = (proceed: () => void) => {
    if (!editorGuard.current?.(proceed)) proceed();
  };
  const selectView = (next: string) =>
    guarded(() => {
      setView(next);
      setQuery("");
      setBrowsing(true);
      setDrawer(false);
    });
  const search = (value: string) =>
    guarded(() => {
      setQuery(value);
      setBrowsing(true);
    });
  const open = (id?: string) =>
    guarded(() => {
      setBrowsing(false);
      setQuery("");
      setDrawer(false);
      onNavigate(projectId, id === project?.home_note_id ? undefined : id);
    });
  const notes = directory.data?.documents ?? [];
  useAssistantElements(
    projectId && directory.data
      ? assistantElementSource(
          {
            resource: "thought",
            projectId,
            application: "思绪工坊",
            locate: ({ element_id }) => {
              if (!notes.some((item) => item.id === element_id)) return false;
              if (!browsing && currentId === element_id) return true;
              if (noteChrome && noteChrome.state !== "saved") return "failed";
              open(element_id);
              return true;
            },
          },
          notes.map((item) => ({
            id: item.id,
            kind: "note",
            name: item.title,
            value: "知识库文档",
            unsaved:
              item.id === currentId &&
              !!noteChrome &&
              noteChrome.state !== "saved",
          })),
          !browsing &&
            note.data &&
            !note.data.deleted_at &&
            note.data.knowledge_base_id === projectId
            ? [note.data.id]
            : [],
        )
      : undefined,
  );
  const save = (saved: Note) => {
    void client.invalidateQueries({ queryKey: thoughtKeys.referenceLists() });
    client.setQueryData(thoughtKeys.note(saved.id), saved);
    void client.invalidateQueries({ queryKey: thoughtKeys.history(saved.id) });
    void client.invalidateQueries({ queryKey: thoughtKeys.projectLists() });
    void client.invalidateQueries({
      queryKey: thoughtKeys.directory(saved.knowledge_base_id),
    });
  };
  const create = (
    parent: string | null = null,
    kind: "note" | "multitable" = "note",
  ) => {
    if (!project) return;
    return run(async () => {
      const n = await createDocument(project, parent, kind);
      open(n.id);
    });
  };
  const backup = (id?: string) =>
    run(async () => download(await downloadBackup(id), "思绪工坊备份.zip"));
  const metadata = (p: KnowledgeBase, field: "title" | "description") =>
    setInput({
      title: field === "title" ? "重命名知识库" : "修改简介",
      initial: p[field] || "",
      apply: (value) => updateKnowledge(p, { [field]: value }),
    });
  const libraryHtml = () =>
    void run(async () => {
      if (noteChrome) await noteChrome.save();
      const { exportLibraryHtml } =
        await import("./knowledge-tools/libraryExport");
      await exportLibraryHtml(project!.id);
    });
  const projectAction = (value: string, p: KnowledgeBase) => {
    if (value === "publish" && canPublish) guarded(() => setPublishing(true));
    if (value === "library-html") libraryHtml();
    if (value === "rename") metadata(p, "title");
    if (value === "description") metadata(p, "description");
    if (value === "cover") {
      setCoverProject(p);
      coverInput.current?.click();
    }
    if (value === "clear-cover")
      void run(() => updateKnowledge(p, { cover_asset_id: null }));
    if (value === "export") void backup(p.id);
    if (value === "trash")
      setConfirm({
        title: "移入知识库回收站？",
        description:
          "知识库及其内容将整体隐藏。恢复后保留原目录和文档回收站状态。",
        apply: async () => {
          await trashKnowledge(p);
          if (projectId) {
            registerNavigationGuard(null);
            editorGuard.current = null;
            onNavigate();
          }
        },
      });
  };
  const treeAction = (value: string, item: NoteSummary) => {
    if (value === "new-document") void create(item.id);
    if (value === "move") {
      setMoving(item);
      setMoveParent("");
    }
    if (value === "delete") {
      const hasChildren = (directory.data?.documents || []).some(
        (doc) => doc.parent_id === item.id,
      );
      if (hasChildren) {
        setDeleteTarget(item);
        return;
      }
      setConfirm({
        title: "文档移入回收站？",
        description: "可在当前知识库的文档回收站恢复。",
        apply: async () => {
          await deleteNote(item);
          if (noteId === item.id) {
            registerNavigationGuard(null);
            editorGuard.current = null;
            open();
          }
        },
      });
    }
  };
  const removeDocument = async (item: NoteSummary, cascade: boolean) => {
    await deleteNote(item, false, cascade);
    const byId = new Map(
      (directory.data?.documents || []).map((doc) => [doc.id, doc]),
    );
    let current = noteId ? byId.get(noteId) : undefined;
    let shouldLeave = noteId === item.id;
    while (cascade && current) {
      if (current.id === item.id) {
        shouldLeave = true;
        break;
      }
      current = current.parent_id ? byId.get(current.parent_id) : undefined;
    }
    if (shouldLeave) {
      registerNavigationGuard(null);
      editorGuard.current = null;
      open();
    }
  };
  const noteMode = !browsing && (!!noteId || !!projectId);
  const noteMoreAction = (value: string) => {
    if (value === "library-html") libraryHtml();
    if (value === "copy" && note.data && !note.data.is_home)
      void (noteChrome ? noteChrome.save() : Promise.resolve(note.data))
        .then(setCopySource)
        .catch(() => {});
    if (value === "import") importInput.current?.click();
    if (value === "save") void noteChrome?.save().catch(() => {});
    if (value === "history") noteChrome?.openHistory();
    if (value === "export-html") noteChrome?.exportNote("html");
    if (value === "export-markdown") noteChrome?.exportNote("markdown");
    if (project && (value === "rename" || value === "description"))
      projectAction(value, project);
  };
  const errors =
    (notice !== "导入完成" ? notice : "") ||
    directory.error?.message ||
    note.error?.message ||
    projects.error?.message ||
    filtered.error?.message;
  useEffect(() => {
    window.dispatchEvent(
      new CustomEvent("future-props:amadeus-context", {
        detail: {
          application: "思绪工坊",
          path: location.pathname,
          projectId,
          title: project?.title || "思绪工坊",
          selection: currentId
            ? {
                id: currentId,
                name: note.data?.title || "文档",
                value: note.data?.title || "",
              }
            : undefined,
          unsaved: !!noteChrome && noteChrome.state !== "saved",
        },
      }),
    );
  }, [projectId, project?.title, currentId, note.data?.title, noteChrome]);
  return (
    <div
      className={`thought-shell knowledge-shell ${projectId ? "inside-knowledge" : ""}`}
    >
      <TransferFeedback progress={activeTransferProgress} />

      {drawer && (
        <button
          className="knowledge-backdrop"
          aria-label="关闭目录遮罩"
          onClick={() => setDrawer(false)}
        />
      )}
      <KnowledgeSidebar
        showThemeToggle={!utilityBar}
        sidebarRef={focus}
        drawer={drawer}
        close={() => setDrawer(false)}
        onBack={onBack}
        onNavigate={onNavigate}
        sections={
          onNavigateSection ? (
            <KnowledgeSections
              active="private"
              navigate={(section) =>
                guarded(() => {
                  if (section === "private") setTrash(false);
                  setDrawer(false);
                  onNavigateSection(section);
                })
              }
            />
          ) : undefined
        }
        discover={() => guarded(() => setDiscovery(!discovery))}
        inside={!!projectId}
        query={query}
        search={search}
        view={view}
        browsing={browsing}
        noteId={noteId}
        home={() => open()}
        selectView={selectView}
        trash={trash}
        selectTrash={(value) => {
          setTrash(value);
          setDrawer(false);
        }}
      >
        <div className="knowledge-directory-label">
          <span>目录</span>
          <button
            type="button"
            className="knowledge-directory-add"
            aria-label="新建文档"
            disabled={!project}
            onClick={() => void create()}
          >
            +
          </button>
        </div>
        {directory.data && (
          <KnowledgeTree
            directory={directory.data}
            activeId={browsing ? undefined : currentId}
            open={open}
            action={treeAction}
            move={(body) => void run(() => moveEntry(project!, body))}
          />
        )}
      </KnowledgeSidebar>
      {publishing && directory.data && (
        <PublicationDialog
          directory={directory.data}
          close={() => setPublishing(false)}
          saved={() => {
            setPublishing(false);
            void refresh();
            onNavigateSection?.("published");
          }}
        />
      )}
      <main className="knowledge-main">
        {discovery && (
          <DiscoveryPanel
            projects={projects.data ?? []}
            navigate={navigateResource}
            close={() => setDiscovery(false)}
          />
        )}
        {templatesOpen && project && (
          <TemplateDialog
            project={project}
            note={note.data}
            save={noteChrome?.save}
            close={() => setTemplatesOpen(false)}
            created={(id) => {
              void refresh();
              open(id);
            }}
          />
        )}
        {copySource && (
          <CopyDialog
            source={copySource}
            projects={projects.data ?? []}
            close={() => setCopySource(null)}
            created={(project, id) => {
              void refresh();
              onNavigate(project, id);
            }}
          />
        )}
        <KnowledgeTopbar
          showAssistant={!utilityBar}
          onExternalSync={
            canSync && noteMode && note.data?.kind === "note"
              ? () => {
                  void (
                    noteChrome ? noteChrome.save() : Promise.resolve(note.data)
                  )
                    .then(() => setSyncOpen(true))
                    .catch((e) =>
                      setNotice(e instanceof Error ? e.message : "保存失败"),
                    );
                }
              : undefined
          }
          documentToolsRef={documentUI.toolsRef}
          noteMode={noteMode}
          busy={busy}
          projectTitle={project?.title}
          libraryTitle={
            !projectId && page !== "thought-workshop-legacy"
              ? trash
                ? "知识库回收站"
                : "我的知识库"
              : undefined
          }
          utilityBar={utilityBar}
          librarySearch={
            !projectId && page !== "thought-workshop-legacy" ? (
              <WorkshopSearch
                label="搜索知识库"
                placeholder="搜索知识库…"
                value={query}
                onChange={setQuery}
              />
            ) : undefined
          }
          currentLabel={note.data?.title || (noteId ? "文档" : "首页")}
          currentId={currentId}
          documents={directory.data?.documents || []}
          noteChrome={noteChrome}
          onOpenProject={() => open()}
          onOpenDocument={open}
          onOpenDirectory={() => setDrawer(true)}
          onImport={() => importInput.current?.click()}
          canPublish={canPublish}
          onToggleReading={
            noteMode ? () => guarded(() => setReading(!reading)) : undefined
          }
          reading={reading}
          onTemplates={() => guarded(() => setTemplatesOpen(true))}
          onCreateDocument={(kind) => void create(null, kind)}
          onBackup={() => void backup()}
          onCreateKnowledge={() =>
            setInput({
              title: "创建知识库",
              apply: async (title) => {
                const created = await createKnowledge(title);
                onNavigate(created.id);
              },
            })
          }
          onNoteAction={noteMoreAction}
          onProjectAction={(value) =>
            project ? projectAction(value, project) : undefined
          }
        />
        {syncOpen && canSync && note.data && (
          <ArticleSyncPanel
            key={note.data.id}
            note={note.data}
            save={noteChrome?.save}
            close={() => setSyncOpen(false)}
          />
        )}
        {errors && (
          <div role="alert" className="thought-error">
            {errors}
            <button className="btn" onClick={() => void refresh()}>
              重试
            </button>
          </div>
        )}
        {busy && (
          <LoadingState
            label="正在处理…"
            variant="region"
            className="knowledge-notice"
          />
        )}
        {!projectId && page !== "thought-workshop-legacy" ? (
          <section className="knowledge-library">
            <div
              className={trash ? "knowledge-cards" : "knowledge-library-grid"}
            >
              {projects.data?.map((p) =>
                trash ? (
                  <ProjectLibraryCard
                    key={p.id}
                    project={p}
                    cover="canvas"
                    coverTitle={p.title}
                    coverContent={
                      p.cover_asset_id ? (
                        <KnowledgeCover assetId={p.cover_asset_id} imageOnly />
                      ) : undefined
                    }
                    metadata={<span>{p.document_count} 篇文档</span>}
                    description={p.description}
                    onOpen={() => {}}
                  >
                    <button
                      className="btn"
                      onClick={() => void run(() => restoreKnowledge(p))}
                    >
                      恢复知识库
                    </button>
                  </ProjectLibraryCard>
                ) : (
                  <KnowledgeLibraryCard
                    key={p.id}
                    project={p}
                    onOpen={() => onNavigate(p.id)}
                    onAction={(value) => projectAction(value, p)}
                  />
                ),
              )}
            </div>
            {projects.isLoading && (
              <LoadingState label="正在加载知识库…" variant="region" />
            )}
            {projects.data?.length === 0 && (
              <div className="knowledge-empty">
                <BookOpen size={40} />
                <h2>{trash ? "回收站为空" : "创建你的第一个知识库"}</h2>
                <p>用文件夹组织文档，随时记录、整理和继续写作。</p>
              </div>
            )}
          </section>
        ) : browsing ? (
          <KnowledgeDocumentResults
            view={view}
            query={query}
            loading={filtered.isLoading}
            items={filtered.items}
            total={filtered.total}
            hasMore={filtered.hasNextPage}
            loadingMore={filtered.isFetchingNextPage}
            onLoadMore={() => void filtered.fetchNextPage()}
            onOpen={open}
            onRestore={(n) => void run(() => restoreNote(n))}
            onDeleteForever={(n) =>
              setConfirm({
                title: "永久删除文档？",
                description: "正文将永久删除。引用的文件仍由文件管理负责清理。",
                apply: async () => {
                  await deleteNote(n, true);
                  if (noteId === n.id) open();
                },
              })
            }
          />
        ) : (
          <>
            {project && !noteId && project.cover_asset_id && (
              <KnowledgeCover assetId={project.cover_asset_id} />
            )}
            {note.isLoading && (
              <LoadingState
                label="正在加载文档…"
                variant="region"
                className="knowledge-notice"
              />
            )}
            {note.data &&
              (!projectId || note.data.knowledge_base_id === projectId) && (
                <Suspense
                  fallback={
                    <LoadingState label="编辑器加载中…" variant="region" />
                  }
                >
                  {note.data.deleted_at ? (
                    <div className="knowledge-empty">
                      <p>这篇文档在回收站中</p>
                      <button
                        className="btn"
                        onClick={() => void run(() => restoreNote(note.data!))}
                      >
                        恢复文档
                      </button>
                    </div>
                  ) : note.data.kind === "multitable" ? (
                    <TableEditor
                      key={`${accountId}:${accountId}:${note.data.id}`}
                      noteId={note.data.id}
                      note={note.data}
                      readOnly={reading}
                      guard={registerEditorGuard}
                    />
                  ) : reading ? (
                    <NoteReaderPane
                      documentChrome={documentUI.chrome}
                      note={note.data}
                      onNavigateHref={navigateResource}
                    />
                  ) : (
                    <NoteEditorPane
                      documentChrome={documentUI.chrome}
                      key={`${accountId}:${accountId}:${note.data.id}`}
                      note={note.data}
                      onSaved={save}
                      onOpen={open}
                      onNavigateHref={navigateResource}
                      onChromeChange={onNoteChromeChange}
                      registerNavigationGuard={registerEditorGuard}
                    />
                  )}
                </Suspense>
              )}
            {note.data && !note.data.deleted_at && (
              <DocumentRelations
                id={note.data.id}
                documents={directory.data?.documents ?? []}
                open={open}
              />
            )}
          </>
        )}
        <input
          ref={coverInput}
          hidden
          type="file"
          accept="image/png,image/jpeg,image/webp,image/gif"
          onChange={(e) => {
            const f = e.target.files?.[0];
            e.target.value = "";
            if (f && coverProject)
              void run(async () => {
                const uploaded = await runTransfer((onProgress) =>
                  uploadImage(f, { onProgress }),
                );
                await updateKnowledge(coverProject, {
                  cover_asset_id: uploaded.asset_id,
                });
              });
          }}
        />
        <input
          ref={importInput}
          hidden
          type="file"
          accept=".zip,.md,.markdown"
          onChange={(e) => {
            const f = e.target.files?.[0];
            e.target.value = "";
            if (f)
              void run(async () => {
                const { importFile } = await import("./portability");
                const result = await importFile(
                  f,
                  projectId && !hubImport
                    ? async () => (await getDirectory(projectId)).knowledge_base
                    : undefined,
                  hubImport,
                );
                setNotice("导入完成，内容与引用附件已保存。" + (result.warnings?.join(" ") || ""));
                if (result.open_note_id) {
                  const importedNote = await getNote(result.open_note_id);
                  onNavigate(importedNote.knowledge_base_id, importedNote.id);
                } else {
                  const active = await listKnowledge("", false);
                  const first = active.find((p) =>
                    result.knowledge_base_ids?.includes(p.id),
                  );
                  onNavigate(first?.id);
                }
              });
          }}
        />
        {hubImport && <aside role="region" aria-label="迁入桌面业务备份">
          <h2>迁入旧桌面的业务内容</h2>
          <p>在旧思绪桌面中导出当前账号的完整业务备份，再选择 ZIP 文件。知识库、文档、历史、表格、模板及引用附件归新 Core 账号，模型连接和原登录不迁入。</p>
          <button type="button" onClick={() => importInput.current?.click()}>选择桌面业务备份</button>
        </aside>}
        <p className="knowledge-import-hint">
          完整备份由服务器校验；Markdown 内容包上限 128 MiB。
        </p>
      </main>
      <TextInputDialog
        open={!!input}
        title={input?.title || ""}
        label="名称或内容"
        initialValue={input?.initial}
        pending={busy}
        error={notice}
        onCancel={() => setInput(null)}
        onConfirm={(value) => {
          const pending = input;
          if (pending) void run(async () => {
            await pending.apply(value);
            setInput(current => current === pending ? null : current);
          });
        }}
      />
      <ConfirmDialog
        open={!!confirm}
        title={confirm?.title || ""}
        description={confirm?.description || ""}
        onCancel={() => setConfirm(null)}
        onConfirm={() => {
          const pending = confirm;
          setConfirm(null);
          if (pending) void run(pending.apply);
        }}
      />
      <ConfirmDialog
        open={!!moving}
        title="移动到"
        description={
          <div>
            <p>选择目标父文档，文档仅在当前知识库内移动。</p>
            <CustomSelect
              ariaLabel="目标父文档"
              value={moveParent}
              options={[
                { value: "", label: "知识库根目录" },
                ...(directory.data?.documents || [])
                  .filter((doc) => {
                    if (!moving || doc.id === moving.id) return false;
                    const blocked = new Set<string>([moving.id]);
                    const walk = (id: string) => {
                      for (const child of directory.data?.documents || []) {
                        if (child.parent_id === id && !blocked.has(child.id)) {
                          blocked.add(child.id);
                          walk(child.id);
                        }
                      }
                    };
                    walk(moving.id);
                    return !blocked.has(doc.id);
                  })
                  .map((doc) => ({ value: doc.id, label: doc.title })),
              ]}
              onChange={setMoveParent}
            />
          </div>
        }
        confirmLabel="移动"
        onCancel={() => setMoving(null)}
        onConfirm={() => {
          const item = moving;
          setMoving(null);
          if (item)
            void run(() =>
              moveEntry(project!, {
                item_id: item.id,
                parent_id: moveParent || null,
              }),
            );
        }}
      />
      <DeleteDocumentDialog
        open={!!deleteTarget}
        title={deleteTarget?.title || ""}
        pending={busy}
        onCancel={() => setDeleteTarget(null)}
        onDeleteSelf={() => {
          const item = deleteTarget;
          setDeleteTarget(null);
          if (item) void run(() => removeDocument(item, false));
        }}
        onDeleteSubtree={() => {
          const item = deleteTarget;
          setDeleteTarget(null);
          if (item) void run(() => removeDocument(item, true));
        }}
      />
    </div>
  );
}
