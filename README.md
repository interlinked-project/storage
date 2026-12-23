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

## Run it as its own program

A copy can run on its own, as the image `ghcr.io/interlinked-project/storage`
(built by the workflow in this repository), so that an app does not carry the
storage inside its own image and changes to one do not rebuild the other. The
app keeps the rules; the copy asks it. Two ways to tell the copy:

- `ACCESS=/path/access.json`: a file with `writers`, `copies` and `files`.
- `DIRECTORY_URL=http://app:8080/directory` and `DIRECTORY_TOKEN`: the copy
  asks the app, which answers the same JSON (the package
  `modules/client/directory` has `Serve` for an app written in Go). The answer
  is used for 5 seconds without asking again, and for 5 minutes more if the app
  does not answer; after that the copy stops taking writes, rather than trust a
  list that may be out of date. Keep this address on a private network, and
  send the token, which the copy sends as a bearer token and never follows to
  another address.

Other settings: `ADDR` (default `:8080`), `DATA` (default `/data`), `STORE_SEED`,
`SELF_URL`, `SETTINGS`, `STORE_S3`. An app that prefers can still link the
library and call `handler.Serve` with its own Directory, as before.

## Keep the files in an S3 bucket

Instead of a folder, a copy can keep its files in a bucket of any service that
speaks the S3 protocol: Amazon S3, MinIO, Cloudflare R2, Backblaze B2, Wasabi.
It needs a bucket, an access key and a secret key that may read, write and list
in it. The endpoint must be https (http only for MinIO on the same computer).

**It is off until you switch it on.** The flag is `STORE_S3=on` in the
environment of the copy (for Docker Compose, a line in the `.env` file). Without
it a copy ignores any bucket in its settings, stays on its disk and says why in
its status. Switching the flag on needs one restart:

```sh
storage copy s3 enable      # writes STORE_S3=on and restarts the copy once
```

(or the "Switch S3 on" button on the Storage page, `storage copy page`).

**After that, changing the place needs no restart.** The copy looks at its
settings file every few seconds. When it names a bucket, the copy tries the
bucket (writes, reads back and lists a small file), copies there what the bucket
lacks while it keeps answering, then copies what arrived meanwhile while writes
wait for a moment, and swaps. If anything fails it stays where it was and shows
the reason in `/status`, on the page and in the tool. Nothing is deleted in the
old place, and a record is never replaced by an older revision.

The secret key goes in the environment, never on the command line:

```sh
storage copy s3 check -s3-endpoint https://s3.eu-west-1.amazonaws.com \
  -s3-region eu-west-1 -s3-bucket my-bucket -s3-prefix copy-one \
  -s3-access-key AKIA... -s3-secret-stdin
storage copy s3 set   <the same flags>   # saves, waits until the copy has moved
storage copy s3 off                      # back to the folder or volume
```

The same is on the Storage page, under "S3 bucket"; the secret key field is
write-only. On a copy run without Compose, `storage settings -file settings.json`
takes the same `-s3-...` flags (and `-s3-off`, `-s3-check`) and only saves them:
a copy with the flag on moves by itself.

Good to know:

- A copy keeps blobs under `PREFIX/blobs/` and records under
  `PREFIX/progress/`. One bucket folder belongs to one copy: two copies must
  not share a folder.
- The cap (`-cap-mb`) still limits what the copy takes. A bucket has no drive,
  so the free-space margin does not apply.
- The secret key is kept in the settings file, readable only by its owner. The
  Storage page and `settings` never show it.
- The storage encrypts nothing: whoever runs the bucket can read and delete
  every file. A bucket is one provider's disk, so it is best as one copy among
  several on different providers.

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
