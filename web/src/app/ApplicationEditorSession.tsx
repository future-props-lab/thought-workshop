import type { ReactNode } from "react";
import {
  createEditorSessionPort,
  EditorSessionProvider,
  editorSessionScope,
} from "@fpl/core-ui/lifecycle";
import { requestApi } from "@platform/api/client";

const port = createEditorSessionPort({
  application: "dsh-thought-workshop",
  request: requestApi,
  legacySupport: true,
});
/** This application owns authentication and persistence; Core owns only the window protocol. */
export function ApplicationEditorSession({
  owner,
  children,
}: {
  owner: string;
  children: ReactNode;
}) {
  return (
    <EditorSessionProvider
      application="dsh-thought-workshop"
      scope={editorSessionScope("dsh-thought-workshop", owner)}
      port={port}
    >
      {children}
    </EditorSessionProvider>
  );
}
