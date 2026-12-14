# Storage

Keeps an app's files on several copies, each on a different machine and run by
someone else if you like. It is a Go client and a small server, and knows
nothing about the app behind it.

## What it keeps

- A **blob** is named by the SHA-256 of its content and never changes.
  **Anyone who knows the name can read it.**
- A **record** is rewritten: only a higher revision replaces it, and deleting
  it leaves a marker, so an older copy cannot bring it back. Only the writers
  can read, list or change records.
- Every copy fetches what it lacks from the others, so a new or returning copy
  fills itself.

A file is at most 6 MB.

## The app says who is who

A `Directory` answers with three lists: the public keys that may write, the
addresses of the copies, and the blobs every copy should hold. In a Go app,
implement it over whatever you trust, such as a contract on a ledger. The
command reads it from a JSON file, again at every question:

```json
{
  "writers": ["<public key, 64 hex characters>"],
  "copies": ["https://one.example.org", "https://two.example.net"],
  "files": []
}
```

## Run a copy

You need Go 1.25 or later.

```sh
go install github.com/interlinked-project/storage/cmd/storage@latest
ADDR=:8080 DATA=./data ACCESS=./access.json storage serve
```

| Variable | What |
|---|---|
| `ADDR` | where to listen |
| `DATA` | the folder for the files |
| `ACCESS` | the JSON file above |
| `STORE_SEED` | optional, 64 hex characters: the copy's own key, to repair records too (add its public key to `writers`) |
| `SELF_URL` | optional: this copy's public address, so it does not repair from itself |
| `SETTINGS` | optional: the owner's limits file |

The server speaks plain HTTP: put it behind HTTPS. A
[web relay](https://github.com/interlinked-project/web-relay) is one way, for a
machine with no open ports.

The owner of a machine limits what a copy takes. Without a settings file it
keeps at most 300 MB.

```sh
storage status http://127.0.0.1:8080
storage settings -file settings.json -cap-mb 500 -min-free 10
```

A copy run with Docker Compose can also be moved to another folder or disk,
from the computer itself. Say how it runs in `storage-settings/copy.json`,
beside the Compose files:

```json
{
  "env_file": ".env",
  "folder_key": "STORE_DIR",
  "project": "myapp",
  "service": "store",
  "compose_files": ["compose.yaml"],
  "status": "http://127.0.0.1:8080",
  "settings": "storage-settings/storage.json"
}
```

The service mounts `${STORE_DIR:-store}:/data`.

```sh
storage copy show
storage copy set -cap 500 -min-free 10
storage copy move /mnt/disk/store   # an empty or new folder
storage copy page                   # http://127.0.0.1:8211, this computer only
```

The command is also a small client:

```sh
STORE_SEED=<seed> storage put http://127.0.0.1:8080 <photo.jpg
storage get http://127.0.0.1:8080 <name> >photo.jpg
```

## Use it from Go

```sh
go get github.com/interlinked-project/storage
```

```go
import (
	client "github.com/interlinked-project/storage/modules/client/storage"
	"github.com/interlinked-project/storage/modules/service/storage"
)

key, err := storage.NewKey(seed) // 32 secret bytes
files := client.Replicas{URLs: urls, Who: key, Directory: app}
name, err := files.PutBlob(ctx, data)
data, err = files.Blob(ctx, name)
err = files.PutRecord(ctx, id, storage.Record{Rev: 1, Data: sealed})
```

## What you trust, and what is not done

- **The storage encrypts nothing.** Encrypt what is private before you store
  it: a copy's owner can read and delete everything on their machine.
- Whoever controls the Directory decides who writes.
- A lone copy is a single point of failure: keep two on different machines.
- `status` is open to anyone: it shows counts, sizes and the last repair error,
  which can name other copies' addresses.
- A signed request stays valid for 5 minutes, and there is no rate limit.
- Blobs cannot be deleted through the server.

## Layout

| Folder | What |
|---|---|
| `modules/client/storage` | the client |
| `modules/handler/storage` | one copy's server |
| `modules/handler/owner` | the Storage page |
| `modules/service/owner` | what the owner of a computer does with a copy |
| `modules/service/storage` | the types both share, keys and settings |
| `modules/internal` | signing, file layout and helpers |
| `cmd/storage` | the command |

Records are served under `/progress`, the name the first app gave them.

## Licence

[Apache-2.0](LICENSE).
