# Changelog

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added

- The report says which Larxus, which Docker and which images were used: the version
  and commit of Larxus, the Docker version, and the ID and repository digest of each
  image. `-json` has the new fields `larxus`, `dockerVersion`, `oldImage` and
  `newImage`.
- A release also publishes larxus as an image for Linux on amd64 and arm64,
  `ghcr.io/phuoctmse/larxus`, tagged like the release, and the README shows how to run
  it in CI. It needs the Docker socket, which is equal to root on the machine.
- `-fail-on-warning` makes a warning of `-read` on old data that the old image never
  printed a break of `old data`, with exit code 1. Without it, it stays a note. It does
  the same for a lost line of an answer on standard error alone.
- `-hostname` sets the host name of every container of both images, for images that
  store their data under it. `recreate` and `old data` were always skipped for them;
  the skip now names the flag.
- `-require` names the checks that must run, such as `-require 'recreate,old data'`,
  or `all`. When one of them did not run and nothing broke, the exit code is 2, not 0,
  and the last line names it.

### Changed

- The project is renamed from Momus to Larxus. Install `larxus`, change the command
  in your CI scripts from `momus` to `larxus`, and use the module path
  `github.com/phuoctmse/larxus` with `go install`. The release 0.1.0 keeps the old
  name. `larxus clean` also removes what it left behind.
- `ports` names the protocol of each port, such as `8080/tcp`.
- `-write` runs two more times on the new image: on its own data after the
  container is recreated, and on the old data.
- `-write` and `-read` are refused with exit code 2 when there is no volume to keep
  the data in. They were ignored before.
- `-command`, `-ready`, `-write` and `-read` refuse a shell operator such as `&&` or
  `|` with exit code 2, unless it is quoted or escaped. They run without a shell, so
  it was passed on as an argument, and the data checks could be ok although nothing
  was stored.
- With `-write`, `recreate` and `old data` say when `-read` printed nothing, so that
  only its exit code was compared.
- A flag after the image names, or another wrong number of arguments, is named in
  one line that points to `larxus -h`. The whole usage text was printed before.

### Fixed

- `-write` or `-read` with `sh -c '...'` no longer counts as lost data when the shell cannot
  find the program of a simple script and exits with 127, as in `cd /x && client put`.
  `data placement`, `recreate` and `old data` are then not checked and ask for a command
  that both images have, as for a missing command without a shell. They were a break. It
  stays a break when the script has another program, as in `cset 42 && cflush`, or anything
  that is not simple, such as `if`, parentheses, `$(...)`, a comment or a redirection to a
  file, when something stands before the shell, as in `env A=1 sh -c`, when the program
  fails in another way, and when `-read` worked in the first run of the new image and is
  not found only on the old data. `-ready` and `-health` do not change.
- `recreate` is a break when `-write` or `-read` works on the old image and fails on
  the new one in their first runs, also when the old image does not restart or does
  not keep its data. It was not checked, and the failed command was not named. After a
  guess of the new image's readiness it stays not checked and names the command.
  A command that the new image lacks is not checked, not a break.
- An interrupted run no longer says that the temporary containers and volumes were
  removed when Docker reported that one of them could not be removed. It says that
  some may be left and to run `larxus clean`.
- An image that exits while `-write`, `-read` or `-health` runs in it is reported as an
  exit, with its log, also when Docker reports the exit late. It could count as a
  command that failed, or stop the run with Docker's error. A run with a command that
  really fails now takes a few seconds longer.
- Without `-ready` and without a `HEALTHCHECK`, a `-write`, `-read` or `-health`
  command that fails on a new image that may still be starting is not checked and
  asks for `-ready`, not a break. So is `data placement` when `-write` failed and
  the image wrote nothing to the volume. A new image that was only slower to start
  broke these checks. A `-read` that fails after `-read` and `-write` succeeded in
  the first run is still a break. A real break can now end with exit code 0, unless
  `-require` names the check.
- `data placement` is not checked, not a break, when the `-write` command is not in
  the new image and that image wrote nothing to the volume, also when readiness was
  known. It asks for a command that both images have, as `recreate` does. It stays a
  break when the old image wrote a file there before `-write` ran and kept it.
- `old data` is not checked, not a break, when the new image fails on the data of an
  old image that was killed while it may still have been starting and that did not
  show that it could still read it. The same image could be a break against itself.
- `recreate` is not checked, not a break, when a new image that may still have been
  starting was killed at its first stop, then does not restart and did not show that
  it could read its data. The same image could be a break against itself.
- Every container of a run uses the image that its tag named at the start. When a tag
  moved during a run, later containers used another image.
- A `-ready` command that one image does not have stops the run with exit code 2 and
  names the image. It was reported as a break of the new image or a failed
  baseline.
- An image that exits while larxus starts a command in it is no longer taken for an
  image without that command. The report says that it exited and shows its log. With
  `-ready` the run stopped with exit code 2, and with `-read` `old data` could be
  skipped.
- When the old image has no `VOLUME`, larxus uses the ones of the new image. The
  checks about data were skipped before, so a break could be missed.
- The report shows up to 25 log lines of a container that exits, not 6, and says
  when earlier ones are left out. The reason was cut off when an image prints
  advice after it.
- `data placement` counts a volume that is mounted inside another one on its own.
  Data that the new image put in an anonymous volume below the volume under test
  was only a note, not a break. Data in a volume under test below an anonymous
  one was noted as written outside.
- `ports` also compares UDP ports. When the new image no longer listened on one, the
  check was ok. When only one image has a UDP port, larxus starts that image again, and
  counts the port only when each start has it.
- `ports` is skipped only for more than about 20,000 sockets, not for about 400.
- `old data` is a break when the new image can read the data of the old one but not
  write to it, for example after a change from root to another user. It was ok
  before. An image that is killed only when it stops on the old data gets a note.
- `old data` no longer breaks at random for a file that the new image writes only
  when it starts on an empty volume. Such a file counted as written later when the
  image was ready within the same second. It is skipped when the files of the new
  image keep changing while larxus lists them.
- `old data` no longer misses that the new image cannot write to the old data when
  it wrote while larxus listed its files, or when its files kept changing then.
  larxus now pauses each container for that list. When Docker cannot pause, it lists
  while the image runs, as before. An image that exits because of the pause is not a
  break when the old image does the same: the run stops with exit code 2. With much
  data, `ports` can now miss a port that opens some seconds after ready, unless
  `-ready` checks it, and `start` an exit that comes only after the image has run
  some more seconds.
- An image that exits by itself a few seconds after it is ready, for example because it
  has no network, is no longer a break of `start` when the old image does the same.
  larxus runs the old image once more before it blames the new one, and stops with exit
  code 2 when both exit.
- `recreate` and `old data` are skipped, with the advice to add `-write`, when there is
  no `-write` and `-read` prints nothing on standard output on both images. They were
  ok before, although no data was checked. `old data` still says when the new image was
  killed on the old data.
- When `-read` prints nothing on standard output on both images, another or a new
  warning is no longer a break of `old data`. It is a note, or a skip without `-write`,
  which skips `recreate` too, and both checks name the lines of the old answer that
  are missing. A new image that prints nothing at all where the old one printed something
  is still a break. With `-fail-on-warning`, so is a new line on standard error, or a
  lost one. Without it, a loss that shows only on standard error is a note with exit
  code 0, and `-require 'old data'` accepts it.
- `recreate` no longer says `DATA LOST` when `-read` only printed more after the
  container was recreated, or other lines where it printed nothing on standard output
  before. It says what changed, and it is still a break. Without `-write`, it no
  longer names `-write` when the old image does not read the same from its own data.
- When the old image wrote nothing to the volumes, `data placement` says where it
  wrote instead.
- The same lines of `-read` in another order are a note, not a break. `old data`
  said that the new image does not see the data, and `recreate` said that data was
  lost when the new image changed the order after a restart. An old image that
  changes its own order no longer makes both checks a skip.
- Lines of `-read` that differ only in the white space at their ends, such as the
  indent, are a note too, not a break.
- When the new image does not read the old data, `old data` names the lines that are
  missing, up to four, or one that is too many. It showed only the first line of the new answer.
- When a `-write`, `-read` or `-health` command fails, the report leaves out the lines
  that the same command also printed when it succeeded, and shows the first one that is
  left. It showed only the first line, often a warning that hid the reason. Without
  `-ready` and without a `HEALTHCHECK`, a failed `-read` of `old data` that is a break
  also says that the new image may not have finished starting.
- Without `-ready` and without a `HEALTHCHECK`, `ports` and `shutdown` no longer judge
  an old image that may still be starting. When it has no open port, or is killed when
  it stops, the check is skipped and asks for `-ready`. It was ok or a note before, so
  a port that closed could be missed. A break of the new image says when that image
  may not have finished starting.
- `data placement` is a break when the new image keeps less than half of the data in
  the volume and writes a similar amount elsewhere. One small file in the volume was
  enough for ok or a note. A place outside the volumes that both images write to, but
  where the new one writes much more, is a note.

### Security

- The password inside a URL is hidden as it was written, decoded and in the usual
  encodings, also when Go cannot parse the URL. With `%20`, lower-case hex such as
  `%2f` or a bare `%` in the password, an image that printed the URL with another
  database name made the report show the password. 0.1.0 has this problem too.
- Every password is hidden when a value holds more than one URL.
- A password in a parameter of a URL or in a connection string is hidden, as in
  `?password=...`, `host=db password=...`, `app:...@tcp(db:3306)/shop` and
  `app:...@/shop`. What follows `password=`, `passwd=`, `pwd=`, `secret=` or `token=`
  in the output is hidden even when it is not from `-e`.
- A value from `-e` is also hidden when an image prints it URL-encoded.
- The start of a secret is hidden when a program cuts it short in its message, or when
  larxus cuts the output after 64 KiB. Up to eight characters can stay visible. When
  the name of a variable looks secret, or its value looks like a key, this also hides a
  host or a folder at the start of the value. The scheme and the host of a URL stay
  readable, and so does the folder in a variable such as `DB_PASSWORD_FILE` or
  `TLS_KEY`. For a name such as `TLS_KEY`, the folder is hidden too when what follows it
  is hidden, as for a match of more than eight characters.
- larxus no longer repeats a value of `-e`, `-v` or `DOCKER_HOST` that it refuses. A
  password typed as `-e PASSWORD:value` was printed. The message says which `-e` or
  `-v` it is instead.

## [0.1.0] - 2026-12-26

### Added

- `momus OLD NEW` runs two images side by side on temporary volumes and reports
  what would break if the new one replaced the old one.
- Checks: start, data placement, recreate, old data, health command, ports,
  user and shutdown. A check that could not run is reported as skipped, with
  the reason.
- Flags: `-e`, `-v`, `-user`, `-ready`, `-write`, `-read`, `-health`,
  `-timeout`, `-settle`, `-stop-timeout`, `-allow-network` and `-json`.
- `-command` replaces the command of both images, like `command` in Compose.
- `-read-only`, `-cap-drop` and `-memory` run both images with a read-only root
  file system, fewer capabilities and a memory limit.
- `momus -version` prints the version, the commit and the Go version.
- `momus clean` removes containers and volumes left by interrupted runs.
- `momus.exe` reaches Docker on Windows through its named pipe, by default
  `npipe:////./pipe/docker_engine`.
- Releases have a zip file with `momus.exe` for Windows on amd64.
- `ports` works wherever Docker runs, also in a VM as with Docker Desktop, on
  amd64 and arm64. It needs no access to the host's processes.
- Exit codes: 0 nothing broke, 1 something broke, 2 could not compare.
- Containers have no network by default.
- Environment values are masked in what momus prints.
- Host folders and existing volumes are refused.
- `scripts/postgres.sh` runs every check on two PostgreSQL images.
- End-to-end tests with images built `FROM scratch`.

### Fixed

- A `-v` path given twice is used once instead of stopping the run.
- When the Docker host's `ps` cannot print the uid, as with BusyBox, only the
  `user` check is skipped instead of stopping the run.
- Each line of an environment value with several lines is masked, so a cut log no
  longer shows part of a private key.
- `old data` no longer blames the new image when the old image cannot use its own
  data after a restart either. The check is skipped.
- An image that exits after it became ready, for example during `-write`, is a
  break of the new image or a failed baseline, instead of an unexplained error.
- `recreate` is no longer ok when `-read` prints nothing on the new image (a
  break) or something else than on the old one (a note).
- Data that `-read` prints together with a warning on standard error no longer
  counts as lost. `old data` shows a new warning as a note.
- `data placement` no longer says that both images write to a volume that the old
  image did not use.
- `shutdown` says so when only the old image ignores the stop signal.

[Unreleased]: https://github.com/phuoctmse/Larxus/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/phuoctmse/Momus/releases/tag/v0.1.0
