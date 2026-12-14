# Storage

Keeps an app's files on several copies, each run by someone else if you like.

- A **blob** is named by the SHA-256 of its content and never changes. Anyone
  who knows the name can read it.
- A **record** is rewritten: only a higher revision replaces it, and deleting
  it leaves a marker. Only the writers can read or change records.
- Every copy fetches what it lacks from the others.

The storage encrypts nothing: the app encrypts what is private.

## The app says who is who

A `Directory` answers with three lists: the public keys that may write, the
addresses of the copies, and the blobs every copy should hold. In a Go app,
implement it over whatever you trust, such as a contract on a ledger. The
command reads it from a JSON file:

```json
{"writers": ["<hex public key>"], "copies": ["https://..."], "files": []}
```

## Run a copy

```sh
ADDR=:8080 DATA=./data ACCESS=./access.json go run ./cmd/storage serve
go run ./cmd/storage status http://127.0.0.1:8080
go run ./cmd/storage settings -file settings.json -cap-mb 500 -min-free 10
```

`STORE_SEED` (64 hex characters) is the copy's key: with it, a copy also repairs
records, and `storage put URL... <file` can write. `SELF_URL` is the copy's own
public address.

## Use it from Go

```go
files := client.Replicas{URLs: urls, Who: key, Directory: app}
name, err := files.PutBlob(ctx, data)
data, err = files.Blob(ctx, name)
```

## What depends on what

A copy trusts its Directory: whoever controls it decides who writes. A lone copy
is a single point of failure, so keep two on different machines.

Records are served under `/progress`, the name the first app gave them.

## Layout

| Folder | What |
|---|---|
| `modules/client/storage` | the client, imported as `client` above |
| `modules/handler/storage` | one copy's server |
| `modules/service/storage` | the types both share, keys and settings |
| `modules/internal` | signing, file layout and helpers |
| `cmd/storage` | the command |
