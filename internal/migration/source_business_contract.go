package migration

// Frozen Source contract: ef9839797833729c62b7e01eadba1ae323ec03dd.
// Core's public sourcebusiness.Reader owns held-FD copying, manifest hashes,
// frozen sidecar checks and late source verification. Thought owns exact ledger,
// table/column/FK/integrity checks and its fixed joins. Selection preserves
// source values; no SQL mutation, job resume, sync execution, import or account
// publication is performed.
//
// Ownership comes from knowledge-base/note/template/publication/sync owners.
// Article members, publishers, authors, readers and external actors do not gain
// ownership or wider community authority. Cross-owner current parents and note
// references fail. Explicit-owner history can reference a genuinely deleted
// resource; it remains Archived, never a fabricated current row or permission.
//
// Original slots follow document.Files (image/attachment/canvas image), typed
// note-reference nodes, knowledge-base/publication covers and provider pin
// tables. Arbitrary text, metadata, vendor block IDs, credentials, remote tokens
// and URLs are not searched for IDs. Current documents/templates require exact
// pin projection; table history retains earlier attachments using historical
// field types. The source multitable/archive.py:normalize_entity supplies old
// optional metadata before journal comparisons. SQL NULL and JSON null both
// mean no checkpoint. Changes/checkpoints never become editing commands.
//
// External sync content/checkpoints contain declared original slots plus inert
// connection/binding/intent/staging references. Official sources and import
// receipts are historical facts only. Reference mutation authority remains
// opaque; only declared resource scopes and asset lists are selected. Unknown
// extensions/tables do not obtain selection or execution semantics. Unknown
// table counts are global; their private rows are never yielded for an owner.
//
// SourceAttested requires successful return of the complete public Reader.
// DatabaseReferencesComplete is finite coverage of this known schema, not
// BundleComplete. All callback yields are provisional until successful return;
// public JSON/fmt refuses private facts. Only the explicit offline export can
// serialize those facts into a 0600 source-hash-bound file. Real source bodies,
// account identities, originals and configuration stay outside version control.
