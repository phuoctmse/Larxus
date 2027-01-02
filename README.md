<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/logo-dark.svg">
    <img src="docs/images/logo.svg" alt="Larxus" height="112">
  </picture>
</h1>

<p align="center"><b>Can the new image replace the old one?</b></p>

<p align="center">
  <a href="https://github.com/phuoctmse/Larxus/actions/workflows/ci.yml"><img src="https://github.com/phuoctmse/Larxus/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/phuoctmse/Larxus/releases"><img src="https://img.shields.io/github/v/release/phuoctmse/Larxus?color=5B3DF5" alt="Release"></a>
  <img src="https://img.shields.io/github/go-mod/go-version/phuoctmse/Larxus?color=5B3DF5" alt="Go version">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-5B3DF5.svg" alt="License: Apache-2.0"></a>
</p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="#first-run">First run</a> ·
  <a href="#in-ci">In CI</a> ·
  <a href="#checks">Checks</a> ·
  <a href="#safety">Safety</a> ·
  <a href="#limits">Limits</a> ·
  <a href="#contributing">Contributing</a>
</p>

Larxus runs two container images the same way, side by side, and reports what would
break if you swapped them: data that no longer lands in your volume, old data the new
image cannot read, health commands that stopped working, ports that closed, a shutdown
that turned into a kill.

<p align="center">
  <img src="docs/images/demo.svg" alt="larxus compares mysql:8.4 with mysql:26.10. Both start, but the new image exits on the data that the old one wrote: 1 of 6 checks found a break." width="760">
</p>

- **No rules to write.** You name the two images. It compares what they do, so there is
  no rule for each product.
- **Your data stays out of it.** Only temporary volumes are used, and there is no
  network by default. See [Safety](#safety).
- **Made for CI.** The exit code says whether something broke, and `-json` prints the
  whole report.
- **One file.** There are no Go dependencies. It needs only Docker.

> [!NOTE]
> Early prototype. See [What it has been tested on](#what-it-has-been-tested-on).

## How it works

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/how-it-works-dark.svg">
  <img src="docs/images/how-it-works.svg" alt="1. Run both images the same way, each with its own temporary volume. 2. Start the new image on the data that the old one wrote. 3. Report what breaks, check by check.">
</picture>

## Example

Two official MySQL images. The new one starts and looks healthy, but it refuses
the data that the old one wrote, as in the picture above.

Going through the version between them works:
larxus finds no break from `mysql:8.4` to `mysql:9.7`, nor from there to
`mysql:26.10`.

<details>
<summary><b>The output as text</b></summary>

```console
$ larxus -e MYSQL_ROOT_PASSWORD=larxus-only -ready 'mysqladmin ping -h 127.0.0.1' mysql:8.4 mysql:26.10

ok     start           both start
ok     data placement  both write to /var/lib/mysql
...
BREAK  old data        on data written by the old image, the new image exited with code 1; last log lines:
                       ...
                       2026-12-26T12:14:10.562586Z 1 [ERROR] [MY-014060] [Server] Invalid MySQL server upgrade: Cannot upgrade from 80413 to 261000. ...
...
ok     ports           both listen on 3306/tcp
ok     user            both run as uid 999
ok     shutdown        both stop on their own with exit code 0

1 of 6 checks found a break. Not checked: 2. (33.3s)
```

`...` marks what is cut here.

</details>

## Install

> [!IMPORTANT]
> There is no release as Larxus yet: v0.1.0 has files and a command called `momus`,
> and `gh attestation verify` accepts its files only with `--repo phuoctmse/Momus`.
> No [image](#with-the-larxus-image) is published yet either.
> Until the next release, install the newest code with Go 1.27+. The module path is
> all lower case:
>
> ```sh
> go install github.com/phuoctmse/larxus@master
> ```

Download the file for your system from the
[latest release](https://github.com/phuoctmse/Larxus/releases/latest) and unpack
it. There are builds for Linux and macOS (amd64 and arm64) and Windows (amd64).
`checksums.txt` has their SHA-256 sums. To check that a file was built by this
repository:

```sh
gh attestation verify FILE --repo phuoctmse/Larxus
```

## First run

Pull both images first; larxus does not do that. The image you run now comes first,
then the one you want. `-write` stores something and `-read` prints it, in temporary
volumes, never in yours. `larxus` is the file you unpacked: put it in your `PATH`, or
write `./larxus`.

### PostgreSQL

```sh
docker pull postgres:17
docker pull postgres:18
larxus -e POSTGRES_PASSWORD=larxus-only \
  -ready 'pg_isready -h 127.0.0.1 -U postgres' \
  -write "psql -U postgres -c 'create table if not exists larxus(x int); insert into larxus values (42)'" \
  -read "psql -U postgres -Atc 'select x from larxus'" \
  postgres:17 postgres:18
```

### Redis

Without `-v`, larxus takes the `VOLUME` of the old image. `redis:7` has `/data`,
but `redis:8` has none, so between two `redis:8` images you need `-v`. With `-e`,
`redis-cli` fails when Redis answers with an error:

```sh
docker pull redis:7
docker pull redis:8
larxus -v /data \
  -ready 'redis-cli -e ping' \
  -write 'redis-cli -e set larxus 42' \
  -read 'redis-cli -e get larxus' \
  redis:7 redis:8
```

<details>
<summary><b>PowerShell, Git Bash and shell operators</b></summary>

In PowerShell, end the lines with a backtick instead of `\`. In Git Bash, run
`export MSYS_NO_PATHCONV=1` first, or it turns `/data` into a Windows path.

`-ready`, `-write` and `-read` run without a shell. A shell operator that is a word of
its own, such as `&&` or `|`, is refused with exit code `2`, and a variable is passed on
as text. Put a command that needs them in `sh -c '...'`.

</details>

## Read the result

The Redis command finds no break, exit code `0`:

```text
ok     start           both start
ok     data placement  both write to /data
ok     recreate        data survives in both
ok     old data        the new image reads data written by the old one
-      health command  add -health with the command from your Compose file
ok     ports           both listen on 6379/tcp
ok     user            both run as uid 999
ok     shutdown        both stop on their own with exit code 0

No break found in 7 checks. This does not prove the swap is safe. Not checked: 1. (13.3s)
```

The PostgreSQL command finds a break in `start` and `old data`, exit code `1`:
`postgres:18` does not start with a volume at `/var/lib/postgresql/data`, where
`postgres:17` keeps its data.

| Line | Means | What to do |
| --- | --- | --- |
| `ok` | The check ran and found no break. | Nothing. |
| `note` | Something differs, but is not counted as a break. | Decide whether it matters to you. |
| `-` | **Not checked.** It may still break. | If the reason names a flag, add it. If the new image did not stay up, fix the `BREAK` first. |
| `BREAK` | The swap would break this. | Do not swap yet. Read the detail; the log of the new image often names the cause. |

A `-` does not change the exit code unless `-require` names that check, so look at
`Not checked` before you trust a `0`.

After a `BREAK`, look at which check broke:

- `start` runs on an empty volume, so converting data does not help there:
  `postgres:18` wants its volume at `/var/lib/postgresql`. Do not just add
  `-v /var/lib/postgresql` to the command above: `postgres:17` keeps its data
  elsewhere, so `recreate` and `old data` become `-` and the exit code is `0`,
  unless `-require` names one of them.
- `old data` means that the new image cannot use the old files. Convert them with the
  database's own tools (for PostgreSQL `pg_upgrade`, or dump and restore) or, where
  the database supports it, go through a version between, as in the
  [example](#example). larxus does not convert data, so `old data` stays a break.

### Exit codes

| Exit code | Meaning |
| --- | --- |
| `0` | nothing broke; checks that `-require` does not name may have been skipped |
| `1` | something broke |
| `2` | could not compare (for example, the old image itself does not start), or a check named by `-require` did not run |

Every report names the larxus version and commit, the Docker version, and the ID of
each image that ran, with its repository digest if it came from a registry. The
text shortens IDs and digests; `-json` has them in full, so keep that one if you
want to repeat a run later.

## In CI

A step for GitHub Actions on `ubuntu-latest`. It fails when the checksum does not
match and when larxus exits with `1` or `2`:

```yaml
- name: compare the Redis images
  env:
    VERSION: X.Y.Z
    SHA256: SHA256_OF_THE_ARCHIVE
  run: |
    archive="$RUNNER_TEMP/larxus.tar.gz"
    curl -fsSL -o "$archive" "https://github.com/phuoctmse/Larxus/releases/download/v$VERSION/larxus_${VERSION}_linux_amd64.tar.gz"
    echo "$SHA256  $archive" | sha256sum --check
    tar -xzf "$archive" -C "$RUNNER_TEMP" larxus
    docker pull redis:7
    docker pull redis:8
    "$RUNNER_TEMP/larxus" -v /data \
      -ready 'redis-cli -e ping' \
      -write 'redis-cli -e set larxus 42' \
      -read 'redis-cli -e get larxus' \
      redis:7 redis:8
```

Take `VERSION` and `SHA256`, the sum of that file in `checksums.txt`, from the
latest release, and change them together. Read [Safety](#safety) before you run
images from pull requests.

### With the Larxus image

There is no release as Larxus yet, so no image is published yet. From the first one
on, each release has an image for Linux (amd64 and arm64) at
`ghcr.io/phuoctmse/larxus`, tagged like the release, such as `vX.Y.Z`. There is no
`latest` tag. Until then, `docker build -t larxus .` in this repository builds it.

> [!WARNING]
> The Docker socket is equal to root on the machine. A container that has
> it can start a privileged container and read or change anything there. Give it only
> to an image that you trust, and do not do so on a shared runner that runs untrusted
> pull requests.

```yaml
- name: compare the Redis images
  env:
    LARXUS: ghcr.io/phuoctmse/larxus:vX.Y.Z
  run: |
    docker pull redis:7
    docker pull redis:8
    docker run --rm --network none \
      -v /var/run/docker.sock:/var/run/docker.sock \
      "$LARXUS" -v /data \
      -ready 'redis-cli -e ping' \
      -write 'redis-cli -e set larxus 42' \
      -read 'redis-cli -e get larxus' \
      redis:7 redis:8
```

What follows the image name goes to larxus: the flags, the output, `-json` and the
exit code are those of the binary. The socket is the only thing the larxus container
needs. It needs no network, and it does not pull images. The containers that it
compares get neither the socket nor a host folder, and no network unless you pass
`-allow-network`.

larxus reads its own environment, not your shell's. To pass a value without writing
it into the command, give it to both: `docker run -e NAME ... "$LARXUS" -e NAME`.

In Git Bash on Windows, run `export MSYS_NO_PATHCONV=1` first, as for the binary, or it
turns `/data` into a Windows path.

## Checks

| Check | Breaks when | Needs |
| --- | --- | --- |
| start | the new image exits, also while it is being checked, or never becomes ready | |
| data placement | the old image writes to the volume, the new one does not, or writes most of that data elsewhere | a volume |
| recreate | data is gone once the container is recreated or never shows, or `-write` or `-read` works on the old image and fails on the new one (a command that the new image lacks is not checked, not a break) | `-write`, `-read` |
| old data | the new image cannot start on, read or write to the old image's data | `-write` and `-read` to be sure |
| health command | your Compose health command fails on the new image | `-health` |
| ports | a TCP or UDP port that was reachable is closed or loopback-only | an amd64 or arm64 image; `-ready` or a `HEALTHCHECK` to be sure |
| user | never breaks; notes that the uid changed | a `ps` that can print `uid` on the Docker host |
| shutdown | the new image ignores the stop signal and is killed | `-ready` or a `HEALTHCHECK` to be sure |

### More about the checks

<details>
<summary><b>When <code>-read</code> prints something else</b></summary>

When the new image prints the lines of `-read` in another order, that is a note, not
a break.

When `-read` prints other warnings on the old data than it did on the old image, that
is a note too. With `-fail-on-warning` it is a break of `old data`, with exit code `1`,
if a line of them is new: the old image printed it neither at first nor after its
container was recreated. Warnings are what the command prints on standard error. When
the old image prints nothing on standard output, a line of its standard error that is
missing on the old data is a break with the flag too, and a line that only comes less
often counts as missing. When `-read` prints nothing on standard output, the flag needs
`-write`: without it the check stays skipped.

```sh
larxus -fail-on-warning -write 'COMMAND' -read 'COMMAND' OLD NEW
```

Without `-write`, `-read` can only show data that the images make themselves. When it
prints nothing on standard output on both, `recreate` and `old data` are skipped, also
when they print warnings on standard error, unless one of the breaks below applies.

When `-read` prints nothing on standard output on both images, what it prints on
standard error is still compared, because a command may answer there alone. `recreate`
and `old data` are a break when the old image printed something and the new one prints
nothing at all. Any other difference is a note with `-write` and a skip without it, and
both checks name up to four lines of the old answer that are missing. With
`-fail-on-warning` the note of `old data` is a break when the new image printed a line
that the old one never printed, or a line of the old answer is missing. Without the
flag, such a loss is only a note with exit code `0`, and `-require 'old data'` accepts
a note.

</details>

<details>
<summary><b>Checks that did not run, and <code>-require</code></b></summary>

A check that could not run is printed as `-` with the reason. It is never
counted as passed, but it does not change the exit code unless `-require` names that
check. In CI, name the checks that must run with `-require`, or `all`. When one of
them did not run and nothing broke, the exit code is `2`, and the last line names it:

```sh
larxus -require 'recreate,old data' -write 'COMMAND' -read 'COMMAND' OLD NEW
```

With `-json` that line goes to standard error. `all` asks for `-health`, `-read` and a
volume: a `VOLUME` of an image or `-v`. Give `-write` too. Without it, `recreate`
and `old data` can still be ok when `-read` prints something on standard output, such as
data that the image made at startup. When it prints nothing there on both images, they
are skipped, so `-require` notices. They are a break instead when the old image printed
something on standard error and the new one prints nothing at all.

</details>

<details>
<summary><b>Images without a <code>HEALTHCHECK</code>, and <code>-ready</code></b></summary>

Give `-ready` when an image has no `HEALTHCHECK`, above all when it needs more than
a moment to start. Without either, larxus only waits until the image stayed up for
`-settle` (3 seconds by default), and that is a guess. The old image may then have no
open port yet, or not handle the stop signal yet. `ports` or `shutdown` is skipped in
that case and asks for `-ready`. When only the new image lacks the port or is killed,
that is still a break, and the report says that the image may not have finished
starting.

The same guess covers commands. On a new image that had no readiness signal, a
failing `-health` makes `health command` not checked, and a failing `-write` or
`-read` in its first run makes `recreate` not checked. `data placement` is not
checked when `-write` failed and the image wrote nothing to the volume. `recreate` is
also not checked when such a new image was killed at its first stop, does not restart,
and did not show that it could read its data. A real break there can end with exit
code `0`; name the checks in `-require` to fail then.
`old data` is not checked when `-read` or `-write` fails on it and they did not
succeed in the first run, or when the new image fails on data of an old image that
was killed and did not show that it could still read it. These stay breaks: a
failure after `-read` and `-write` succeeded in the first run, a new image that
exits, a `-health` command that is not in the image, and old files that its user
cannot write. When `-read` fails on old data and the break stays, the report still
says that the image may not have finished starting.

</details>

<details>
<summary><b>How commands run</b></summary>

`-command` replaces the `CMD` of both images, like `command` in a Compose file:
an `ENTRYPOINT` still runs and gets it as arguments. Without it, or when it is
empty, each image runs its own command. larxus splits it into arguments, so
nothing expands variables in it.

`-ready`, `-write` and `-read` run without a shell, so they work on images that
have none. `-health` runs through `/bin/sh`, as Docker does for `CMD-SHELL`.
The `-ready` command must be in both images; otherwise larxus stops with exit
code 2. When the new image lacks the `-write` command and wrote nothing to a volume,
`data placement` is not checked. It stays a break when the old image wrote a file
there before `-write` ran and kept it.

In `-command`, `-ready`, `-write` and `-read`, these shell operators are refused with
exit code 2 when they are a word of their own: `&&`, `||`, `|`, `|&`, `;`, `&`, `<`, `>`,
`>>`, `1>`, `2>`, `2>>`, `&>`, `2>&1` and `>&2`. If the images have a shell, write
`-write "sh -c 'first && second'"`. Quoted or escaped, as in `find ... \;`, they are
passed on as arguments. So is anything else, such as `2>/dev/null` or `a;`. A command
of several lines is not refused: it is split at the line ends too, into one command.

</details>

<details>
<summary><b>How often each image runs</b></summary>

Apart from the starts for ports below, the new image runs `-write` up to three times and
the old image once. The new image runs it from empty, after its container is recreated,
and on the old image's data. When the new image exited, the old one may run it a second
time, on volumes of its own that are thrown away: larxus then looks whether it exits too.

When only one image has a UDP port open, larxus starts that image once or twice more,
from empty and with the same commands, to see whether it always opens that port.

</details>

<details>
<summary><b>Volumes and host names</b></summary>

Volumes default to the `VOLUME`s of the old image, or of the new one if the old one
has none. If neither has any, `-write` and `-read` need `-v`.

Some images store their data under the container's host name. Docker gives every
container a new one, so the data is not found again, and `recreate` and `old data` are
skipped. If you set `hostname:` in your Compose file, or `docker run --hostname`, pass
the same name with `-hostname`. Every container of both images then gets it. Without
it, `recreate` says `DATA LOST` when only the new image stores its data this way. That
needs `-write` and `-read`; `recreate` is skipped without them.

</details>

<details>
<summary><b>Limits such as memory and capabilities</b></summary>

If you run your image with limits, pass the same ones. They apply to both
images, so a new image that breaks only under them is found:

```sh
larxus -read-only -cap-drop ALL -memory 512m OLD NEW
```

</details>

## Safety

- **Your data is never mounted.** Only temporary volumes are used; `-v` refuses
  host folders and existing volumes.
- **No network by default.** The containers cannot send mail, run migrations or
  read a queue. `-allow-network` turns that off.
- **Values given with `-e` are hidden** in what larxus prints, and so are the
  passwords inside URLs and connection strings. Short or numeric values are shown
  unless the variable's name looks sensitive. When a program cuts a secret short,
  its start is hidden too, except for up to eight characters. This cannot find every
  secret: an image may print one in another form, such as base64, or only its end.
  Read a report before you share it. The [limits](docs/DESIGN.md#masking) are listed.
  A secret written in `-command` is usually not hidden if an image prints it; use
  `-e`.
- **Nothing is collected or sent.**
- Access to Docker is equivalent to root on the machine. Do not run images from
  untrusted pull requests on a shared runner.
- If larxus itself is killed, `larxus clean` removes what it left behind.
  It removes only resources with larxus's label, including those of a run
  that is still going. It also removes what Momus v0.1.0, the former name of
  Larxus, left behind under its own label.

## Limits

- One container at a time: no Compose files, no dependencies between services.
- `-read-only` makes `/tmp` read-only too, unless a volume is mounted there.
- After an image is ready, larxus pauses its container while it lists the files on
  its volumes, which takes long with much data. An image that takes such a stop for
  a hang may exit. When the old image does so too, the run stops with exit code `2`.
  A port that opens some seconds after ready can be missed; a `-ready` that checks the
  port avoids that. So can an exit that comes only after the image has run some more
  seconds. When Docker cannot pause, as rootless Docker on cgroup v1, the
  image keeps running: a write during the list then counts as made before it was
  ready, and `old data` can miss that the new image cannot write there.
- `ports` leaves out ports from 32768 up. It does not tell IPv4 from IPv6.
- When an image opens a UDP port on only some starts, `ports` may leave that port out,
  and names it then. It can also give a false break, even for an image against itself,
  because the image that lacks the port is not started again.
- `ports` is also skipped when a container has more than about 20,000 sockets.
- `ports` is skipped for images that are neither amd64 nor arm64.
- A new image can damage old data and only warn about it. `-read` checks only the
  lines it prints, so a damaged index stays hidden when `-read` just lists the data.
  A `-read` that looks each value up through the index finds more.
- larxus keeps the first 64 KiB of what `-read` prints, warnings included. A warning
  that comes after a longer list is not seen.
- An old image that never opens a port needs `-ready` or a `HEALTHCHECK` for a result
  in `ports`.
- Some data folders are expected to be thrown away and are ignored: `/tmp`,
  `/run`, `/var/cache`, `/var/log`.
- "No break found" means these checks found none. It does not prove the swap is safe.

## What it has been tested on

Docker Official Images in their newest releases of December 2026, on Docker Desktop:

| Image | From | To |
| --- | --- | --- |
| PostgreSQL | 17, 18 | 19 |
| MySQL | 8.4, 9.7 | 26.10 |
| MySQL to MariaDB | 26.10 | 13.1 |
| MariaDB | 11.8 | 13.1 |
| MongoDB | 8.0, 8.3 | 9.0 |
| Redis | 7 | 8, and back |
| RabbitMQ | 3.13, 4.2 | 4.4 |
| InfluxDB | 1.8 | 2.10 |
| nginx | 1.30 | 1.31 |

<details>
<summary><b>Other images, and the ones made for the tests</b></summary>

- Images pulled from a registry, on Docker Desktop: PostgreSQL 16 to 16, 16 on
  Alpine and 17, PostgreSQL 17 to 18, Redis 7 to 7 and Valkey 8, and nginx to
  nginx-unprivileged.
- Fifty small images built `FROM scratch`: fourteen broken in one way each,
  three that break only under a limit, two for `-command`, two that only warn,
  one that only changes the order of lines, one without a `VOLUME`, two with data
  that all may read, two that write a file only on an empty volume, one that stores
  its data under its host name, one that starts slowly, one whose data a kill during
  setup damages, five with UDP ports, two with
  a large file in the volume, three with large sparse files there, two of which change
  a file while larxus lists them, one that only changes the mode of a folder, one that is
  slow to answer, one that never answers, one that deletes its data at start, one that
  looks for it in another file, two that write nothing at start, one of them
  without a shell, three that behave alike and must raise nothing
  (`e2e/`).
- Real PostgreSQL 16 binaries in images that imitate the paths and user IDs of
  the official and the hardened image.

</details>

## Build and run

`docker build -t larxus .` builds the [image](#with-the-larxus-image) without Go on
your machine.

Needs Go 1.27+ and Docker on Linux, macOS, WSL or Windows. There are no Go
dependencies.

```sh
go build -o larxus .
docker pull OLD && docker pull NEW
./larxus -e NAME=value OLD NEW
```

On Windows, build `larxus.exe` with `go build -o larxus.exe .`. It reaches Docker
through its named pipe. This was tried with Docker Desktop. `scripts/dev.ps1` runs
larxus in a Linux container instead:

```powershell
scripts/dev.ps1 run <larxus arguments>
scripts/dev.ps1 test
scripts/dev.ps1 e2e
```

`DOCKER_HOST` can name another unix socket (`unix:///path`) or, on Windows,
another pipe on the same machine (`npipe:////./pipe/NAME`).

`scripts/postgres.sh OLD NEW` runs every check on two PostgreSQL images.

`larxus -version` prints the version, the commit and the Go version.

## Tests

```sh
go test ./...                                    # fast, no Docker
go test -tags e2e -count=1 -timeout 18m ./e2e    # about 10 minutes, needs Docker, no registry
```

## Contributing

A wrong result is the most useful report: use the
[wrong result form](https://github.com/phuoctmse/Larxus/issues/new?template=wrong_result.yml).
To change something, see [CONTRIBUTING.md](CONTRIBUTING.md), the
[code of conduct](CODE_OF_CONDUCT.md), [SECURITY.md](SECURITY.md) and the
[changelog](CHANGELOG.md).

## License

Apache-2.0. Not affiliated with Docker, Inc.
