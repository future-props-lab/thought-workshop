import { ApplicationUpdateNotice } from "@fpl/core-ui/lifecycle";
import { recoverPage } from "@app/recovery";
export function ApplicationUpdate() {
  return (
    <ApplicationUpdateNotice
      application="dsh-thought-workshop"
      onRefresh={() => recoverPage()}
    />
  );
}
