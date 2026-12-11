package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assetapi"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/dispatch"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediarender"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/fpl-core/packages/go/embedded"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/thought-workshop/internal/httpapi"
	"github.com/future-props-lab/thought-workshop/internal/schema"
	"github.com/future-props-lab/thought-workshop/internal/storage"
)

func definition() apphost.Definition {
	return apphost.Definition{DisplayName: "思绪工坊", HomePath: "/apps/thought-workshop", Embedded: embedded.Provider{}, ApplicationID: "dsh-thought-workshop", Version: "0.6.0-dev", Port: 9363, Editors: true, Upgrade: schema.Upgrade, Initialize: func(ctx context.Context, root string) error {
		if err := schema.Initialize(ctx, root); err != nil {
			return err
		}
		if err := dispatch.Initialize(ctx, root); err != nil {
			return err
		}
		return os.Mkdir(filepath.Join(root, "staging"), 0700)
	}, Open: func(ctx context.Context, runtime apphost.Runtime) (http.Handler, func() error, error) {
		db, err := schema.Open(ctx, runtime.Root, "thought")
		if err != nil {
			return nil, nil, err
		}
		filesDB, err := schema.Open(ctx, runtime.Root, "assets")
		if err != nil {
			db.Close()
			return nil, nil, err
		}
		renderDB, err := schema.Open(ctx, runtime.Root, "rendering")
		if err != nil {
			filesDB.Close()
			db.Close()
			return nil, nil, err
		}
		dispatchDB, err := dispatch.Open(ctx, runtime.Root)
		if err != nil {
			renderDB.Close()
			filesDB.Close()
			db.Close()
			return nil, nil, err
		}
		cleanup := func() error { return errors.Join(dispatchDB.Close(), renderDB.Close(), filesDB.Close(), db.Close()) }
		files, err := assets.New(ctx, filesDB, filepath.Join(runtime.Root, "assets"))
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		files, err = configureSourceOriginals(ctx, runtime, filesDB, files)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		refs, err := retention.New(db, files, "thought_reference_mutations", "thought")
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		if err := refs.RecoverExclusive(ctx); err != nil {
			cleanup()
			return nil, nil, err
		}
		if err := refs.ResumePending(ctx); err != nil {
			cleanup()
			return nil, nil, err
		}
		store := storage.New(db, files, refs)
		if _, e := os.Lstat(filepath.Join(runtime.Root, "application-source-publication.json")); e == nil {
			raw, e := privatefile.Read(filepath.Join(runtime.Root, "application-source-publication.json"), 64<<20)
			var p publication.Provider
			if e != nil || json.Unmarshal(raw, &p) != nil {
				cleanup()
				return nil, nil, fmt.Errorf("来源上传历史归属未确认")
			}
			store.SourceUploads, e = storage.OpenSourceUploadHistory(ctx, runtime.Root, p)
			if e != nil {
				cleanup()
				return nil, nil, e
			}
		} else if !os.IsNotExist(e) {
			cleanup()
			return nil, nil, e
		}
		if err := store.RecoverImportsExclusive(ctx); err != nil {
			cleanup()
			return nil, nil, err
		}
		workers, cancel := context.WithCancel(context.Background())
		var group sync.WaitGroup
		group.Go(func() { refs.Run(workers) })
		group.Go(func() { files.RunCleanup(workers) })
		group.Go(func() { store.RunImportOutcomes(workers) })
		closeApplication := func() error { cancel(); group.Wait(); return cleanup() }
		runtime.Editors.Configure(storage.EditorFlush, func(ctx context.Context) ([]protocol.LifecycleBlocker, error) {
			local, err := store.LifecycleBlockers(ctx)
			if err != nil {
				return nil, err
			}
			calls, err := dispatchDB.LifecycleBlockers(ctx)
			if err != nil {
				return nil, err
			}
			jobs, err := ownedLifecycleJobs(ctx, filesDB, renderDB)
			if err != nil {
				return nil, err
			}
			return append(append(local, calls...), jobs...), nil
		})
		mux := http.NewServeMux()
		imageEngine := mediarender.PythonEngine{Python: os.Getenv("FPL_MEDIA_ENGINE_PYTHON"), Script: os.Getenv("FPL_MEDIA_ENGINE_SCRIPT")}
		renderer := mediarender.NewWithVideo(imageEngine, mediarender.VideoEngine{FFmpeg: filepath.Join(os.Getenv("FPL_MEDIA_ENGINE_TOOL_DIRECTORY"), "ffmpeg"), Encoder: imageEngine})
		(httpapi.Thought{Store: store, Models: runtime.Core, Accounts: runtime.Core, Staging: filepath.Join(runtime.Root, "staging"), Renderer: renderer}).Install(mux)
		(httpapi.FileBrowser{Store: store}).Install(mux)
		(assetapi.Library{Store: files}).Install(mux)
		(assetapi.Content{Store: files, Renderer: renderer}).Install(mux)
		if err := httpapi.InstallAssistantOperations(mux, runtime.Peers); err != nil {
			return nil, nil, errors.Join(err, closeApplication())
		}
		return mux, closeApplication, nil
	}}
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := apphost.Run(ctx, os.Args[1:], definition()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
