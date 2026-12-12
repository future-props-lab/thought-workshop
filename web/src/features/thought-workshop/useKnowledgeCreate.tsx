import { useLayoutEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { TextInputDialog } from "@fpl/controls";
import {
  ProjectCreateRecovery,
  useProjectCreate,
} from "@fpl/project-library/management";
import { createKnowledge, getKnowledge, listKnowledge } from "./knowledgeApi";
import { thoughtKeys } from "./queryKeys";

export function useKnowledgeCreate(
  owner: string | null,
  onOpen: (id: string) => void,
) {
  const client = useQueryClient();
  const [editing, setEditing] = useState(false);
  const [error, setError] = useState("");
  useLayoutEffect(() => {
    setEditing(false);
    setError("");
  }, [owner]);

  // Search and trash filters replace the visible query. Observe the unfiltered
  // list without fetching it so a filter change cannot discard a pending retry.
  const queryKey = thoughtKeys.projects();
  useQuery({
    queryKey,
    queryFn: ({ signal }) => listKnowledge("", false, signal),
    enabled: false,
  });
  const refresh = () => {
    const lists = { queryKey: thoughtKeys.projectLists() };
    void client.cancelQueries(lists);
    void client.invalidateQueries(lists);
  };
  const create = useProjectCreate(
    { owner, queryKey, enabled: !!owner },
    {
      prepare: (title: string, operationId) => () =>
        createKnowledge(title, operationId),
      reload: getKnowledge,
    },
    {
      onSuccess: ({ id }) => {
        refresh();
        onOpen(id);
      },
      onUnconfirmed: refresh,
      onError: (cause) => {
        // Only an initial submission came from an editable dialog. A rejected
        // retry (including a deleted project) should leave the list visible.
        if (editing) setEditing(true);
        else refresh();
        setError(cause instanceof Error ? cause.message : "创建失败，请重试。");
      },
    },
  );
  return {
    pending: create.isPending,
    markRemoved: create.markRemoved,
    start:
      owner && !create.isPending && !create.needsReview
        ? () => {
            setError("");
            setEditing(true);
          }
        : undefined,
    feedback: owner && (
      <>
        <TextInputDialog
          open={editing || (create.isPending && !create.needsReview)}
          title="创建知识库"
          label="名称或内容"
          pending={create.isPending}
          error={error}
          onCancel={() => {
            setEditing(false);
            setError("");
          }}
          onConfirm={(value) => {
            setEditing(false);
            setError("");
            create.mutate(value);
          }}
        />
        <ProjectCreateRecovery create={create} />
        {!editing && error && (
          <p className="thought-error" role="alert">
            {error}
          </p>
        )}
      </>
    ),
  };
}
