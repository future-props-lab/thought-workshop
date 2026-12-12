import { useState } from "react";
import {
  ProjectCreateRecovery,
  useProjectHome,
} from "@fpl/project-library/management";
import { WorkshopHomeFrame, type CoreHomeProps } from "@fpl/core-ui";
import { AccountAccessProvider } from "@platform/auth/AccountAccess";
import { ArrowRight, BookOpen, FolderOpen, Layers, Plus } from "lucide-react";
import { listKnowledge, createKnowledge, getKnowledge } from "../knowledgeApi";
import { thoughtKeys } from "../queryKeys";
import { relativeTime } from "@shared/lib/date";
import { ProjectCoverPreview } from "@shared/ui/project-library/cards";
import { TextInputDialog } from "@fpl/controls";
import "./home.css";
import hero from "./assets/hero.png";
import { KnowledgeCover } from "../KnowledgeCover";

function HomeContent({
  mascot,
  account,
  writable,
}: CoreHomeProps & { writable: boolean }) {
  const [error, setError] = useState("");
  const [dialog, setDialog] = useState(false);
  const { projects, create } = useProjectHome({
    owner: account.id,
    enabled: writable,
    queryKey: thoughtKeys.projects("", false),
    listProjects: (signal) => listKnowledge("", false, signal),
    prepare: (value: string, operationId: string) => {
      const name = value.trim();
      return () => createKnowledge(name, operationId);
    },
    reload: (id) => getKnowledge(id),
    onOpen: (id) =>
      window.location.assign(
        `/apps/thought-workshop/knowledge-bases/${encodeURIComponent(id)}`,
      ),
    onError: (error) =>
      setError(error instanceof Error ? error.message : "创建失败，请重试。"),
    onUnconfirmed: () => {
      setDialog(false);
      setError("");
    },
  });
  const blocked = create.isPending || create.needsReview;
  const recent = [...(projects.data ?? [])]
    .sort(
      (a, b) =>
        b.updated_at.localeCompare(a.updated_at) || a.id.localeCompare(b.id),
    )
    .slice(0, 3);
  return (
    <>
      <WorkshopHomeFrame
        title="思绪工坊"
        icon={<BookOpen aria-hidden />}
        className="workshop-home-frame--knowledge"
        links={
          <a href="/apps/thought-workshop">
            <BookOpen aria-hidden />
            知识库
          </a>
        }
        headline={
          <>
            让零散想法，
            <br />
            慢慢长成体系。
          </>
        }
        description="记录、整理，把思考留在这里。"
        primaryAction={
          <a
            className="workshop-home-frame__primary"
            href="/apps/thought-workshop"
          >
            <BookOpen aria-hidden />
            打开知识库
          </a>
        }
        secondaryAction={
          writable && (
            <button
              disabled={blocked}
              onClick={() => {
                setError("");
                setDialog(true);
              }}
            >
              新建知识库
            </button>
          )
        }
        illustration={{ src: hero, alt: "思绪工坊的创作场景插画" }}
        mascot={mascot}
      >
        <ProjectCreateRecovery create={create} />
        {error && !dialog && (
          <p className="workshop-home-frame__notice" role="alert">
            {error}
          </p>
        )}
        <section
          className="workshop-home-frame__recent"
          aria-labelledby="home-recent-heading"
        >
          <div className="workshop-home-frame__section-heading">
            <h2 id="home-recent-heading">最近知识库</h2>
            <a href="/apps/thought-workshop">
              全部知识库
              <ArrowRight aria-hidden />
            </a>
          </div>
          {projects.isError && (
            <div className="workshop-home-frame__notice" role="alert">
              <span>暂时无法读取最近知识库</span>
              <button onClick={() => void projects.refetch()}>重新加载</button>
            </div>
          )}
          {projects.isPending ? (
            <div
              className="workshop-home-frame__grid"
              aria-label="正在读取项目"
              aria-busy="true"
            >
              {[0, 1, 2].map((i) => (
                <div className="workshop-home-frame__skeleton" key={i} />
              ))}
            </div>
          ) : recent.length ? (
            <div className="workshop-home-frame__grid">
              {recent.map((project) => (
                <article
                  className="workshop-home-frame__project"
                  key={project.id}
                >
                  <button
                    className="workshop-home-frame__cover"
                    aria-label={`打开 ${project.title}`}
                    onClick={() =>
                      window.location.assign(
                        `/apps/thought-workshop/knowledge-bases/${encodeURIComponent(project.id)}`,
                      )
                    }
                  >
                    {project.cover_asset_id ? (
                      <KnowledgeCover
                        assetId={project.cover_asset_id}
                        imageOnly
                        fallback={
                          <ProjectCoverPreview
                            namespace="knowledge"
                            projectId={project.id}
                            title={project.title}
                            preview={project.preview}
                          />
                        }
                      />
                    ) : (
                      <ProjectCoverPreview
                        namespace="knowledge"
                        projectId={project.id}
                        title={project.title}
                        preview={project.preview}
                      />
                    )}
                  </button>
                  <div className="workshop-home-frame__project-copy">
                    <div>
                      <h3>
                        <a
                          href={`/apps/thought-workshop/knowledge-bases/${encodeURIComponent(project.id)}`}
                        >
                          {project.title}
                        </a>
                      </h3>
                      <p className="workshop-home-frame__metadata">
                        {project.document_count} 篇文档
                      </p>
                      <time dateTime={project.updated_at}>
                        {relativeTime(project.updated_at)}
                      </time>
                    </div>
                    <a
                      className="workshop-home-frame__continue"
                      href={`/apps/thought-workshop/knowledge-bases/${encodeURIComponent(project.id)}`}
                    >
                      打开知识库
                      <ArrowRight aria-hidden />
                    </a>
                  </div>
                </article>
              ))}
            </div>
          ) : (
            !projects.isError && (
              <div className="workshop-home-frame__empty">
                <FolderOpen aria-hidden />
                <h3>这里将展示你的知识库</h3>
                <p>
                  {writable
                    ? "从上方开始，留下你的第一份创作。"
                    : "可以访问的内容会显示在这里。"}
                </p>
              </div>
            )
          )}
        </section>
      </WorkshopHomeFrame>
      <TextInputDialog
        open={dialog}
        title="新建知识库"
        label="名称"
        initialValue="未命名知识库"
        confirmLabel="创建并打开"
        maxLength={120}
        pending={create.isPending}
        confirmDisabled={blocked}
        error={error}
        onCancel={() => {
          if (!create.running()) setDialog(false);
        }}
        onConfirm={(value) => {
          if (writable && value.trim() && !blocked) create.mutate(value);
        }}
      />
    </>
  );
}
export default function ThoughtHome(props: CoreHomeProps) {
  const writable = props.account.permissions.includes("content.write");
  return (
    <AccountAccessProvider
      userId={props.account.id}
      permissions={props.account.permissions}
    >
      <HomeContent
        key={`${props.account.id}:${writable}`}
        {...props}
        writable={writable}
      />
    </AccountAccessProvider>
  );
}
