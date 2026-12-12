// Same-account tabs may view a note through different authorized routes.
// Only the reader knows its publication and parent. Send no document data.
function openChannel(owner: string | null, note: string) {
  if (!owner || !note) return;
  try {
    return new BroadcastChannel(
      JSON.stringify(["fpl:thought:revision", owner, note]),
    );
  } catch {
    // BroadcastChannel is optional, including in restricted browser contexts.
    return;
  }
}

function close(channel: BroadcastChannel) {
  try {
    channel.close();
  } catch {
    // Cleanup must not change the outcome of a completed save.
  }
}

export function publishResourceRevision(
  owner: string | null,
  note: string,
  revision: number,
) {
  if (!Number.isSafeInteger(revision) || revision < 0) return;
  const channel = openChannel(owner, note);
  if (!channel) return;
  try {
    channel.postMessage({ revision });
  } catch {
    // The server receipt is authoritative. Other tabs can refetch on focus.
  } finally {
    close(channel);
  }
}

export function subscribeResourceRevisions(
  owner: string | null,
  note: string,
  onRevision: (revision: number) => void,
) {
  const channel = openChannel(owner, note);
  if (!channel) return;
  let active = true;
  try {
    channel.onmessage = ({ data }: MessageEvent<unknown>) => {
      if (
        !active ||
        !data ||
        typeof data !== "object" ||
        !("revision" in data) ||
        Object.keys(data).length !== 1 ||
        typeof data.revision !== "number" ||
        !Number.isSafeInteger(data.revision) ||
        data.revision < 0
      )
        return;
      onRevision(data.revision);
    };
  } catch {
    close(channel);
    return;
  }
  return () => {
    active = false;
    try {
      channel.onmessage = null;
    } catch {
      // Even a retained listener is inactive after teardown.
    }
    close(channel);
  };
}
