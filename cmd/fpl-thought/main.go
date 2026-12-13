package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assetapi"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/dispatch"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediarender"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourceassets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/workshop"
	"github.com/future-props-lab/fpl-core/packages/go/embedded"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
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
	}, Open: openWorkshop}
}

func openWorkshop(ctx context.Context, runtime apphost.Runtime) (http.Handler, func() error, error) {
	return workshop.Open(ctx, runtime, "thought", schema.Open, func(w *workshop.Services) (http.Handler, error) {
		db, filesDB, renderDB := w.Business, w.Assets, w.Rendering
		dispatchDB, err := dispatch.Open(ctx, runtime.Root)
		if err != nil {
			return nil, err
		}
		w.OnClose(dispatchDB.Close)
		bindings := sourceassets.SourceOriginalBindings{DB: filesDB, Application: "dsh-thought-workshop", Service: "thought"}
		files, err := workshop.OpenLibrary(ctx, runtime, bindings)
		if err != nil {
			return nil, err
		}
		refs, err := retention.New(db, files, "thought_reference_mutations", "thought")
		if err != nil {
			return nil, err
		}
		if err := refs.RecoverBeforeServing(ctx); err != nil {
			return nil, err
		}
		store := storage.New(db, files, refs)
		if _, e := os.Lstat(filepath.Join(runtime.Root, "application-source-publication.json")); e == nil {
			raw, e := privatefile.Read(filepath.Join(runtime.Root, "application-source-publication.json"), 64<<20)
			var p publication.Provider
			if e != nil || json.Unmarshal(raw, &p) != nil {
				return nil, fmt.Errorf("来源上传历史归属未确认")
			}
			store.SourceUploads, e = storage.OpenSourceUploadHistory(ctx, runtime.Root, p)
			if e != nil {
				return nil, e
			}
		} else if !os.IsNotExist(e) {
			return nil, e
		}
		if err := store.RecoverImportsExclusive(ctx); err != nil {
			return nil, err
		}
		w.AddWorkers(refs.Run, files.RunCleanup, store.RunImportOutcomes)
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
		renderer := mediarender.FromEnvironment(os.Getenv)
		(httpapi.Thought{Store: store, Models: runtime.Core, Accounts: runtime.Core, Staging: filepath.Join(runtime.Root, "staging"), Renderer: renderer}).Install(mux)
		(httpapi.FileBrowser{Store: store}).Install(mux)
		(assetapi.Library{Store: files}).Install(mux)
		(assetapi.Content{Store: files, Renderer: renderer}).Install(mux)
		if err := httpapi.InstallAssistantOperations(mux, runtime.Peers); err != nil {
			return nil, err
		}
		return mux, nil
	})
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := apphost.Run(ctx, os.Args[1:], definition()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
