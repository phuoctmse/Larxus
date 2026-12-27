# Design

Code in this repository has no comments. This file holds the reasons that the
code cannot show.

## Running the two images

- Both images run at the same time and with the same options.
- Each image gets its own temporary volumes. It runs twice: once from empty,
  then again on the same volumes after its container is deleted. The second run
  shows whether the data survives.
- After that, the new image starts once on the volumes that the old image wrote.
- `old data` is skipped when the old image cannot restart on its own data, or does
  not read the same from it. The new image is then not to blame.
- People mount what the old image documents, so its `VOLUME`s are the default
  for `-v`.
- An old image without a `VOLUME` may still keep data. The new image's `VOLUME`s
  are then the best guess, and momus says that it uses them. Otherwise a rollback
  to an image that has one would be compared without its data.
- `-write` and `-read` without any volume are refused. Nothing could survive the
  container, so every check that uses them would be skipped.
- `-command` goes to every container, also the one on the old data. Only then
  does each run start what a Compose file would start. It replaces `CMD` and not
  `ENTRYPOINT`, as `command` in Compose does. An image that gained an
  `ENTRYPOINT` can break under it, and the report should show that.
- An empty `-command` counts as not given, like the other command flags. Docker
  cannot clear a `CMD` this way: it uses the image's own when it gets none.
- If the old image itself does not work, there is nothing to compare with. momus
  then stops with a `BaselineError`.

## Limits

- `-read-only`, `-cap-drop` and `-memory` have the names that `docker run` uses.
  They apply to every container of a run, so a limit that the old image cannot
  stand ends in a `BaselineError`.
- `docker run -m` alone also allows as much swap as memory. momus allows none:
  otherwise the same image would be killed on a machine without swap and only
  be slow on one with swap. A kernel that cannot limit swap ignores this.
- Docker drops a memory limit with only a warning when the machine cannot apply
  it. momus reads the limit back and stops when it is gone, because the result
  would be about a run without a limit.
- Docker checks the capability names, so momus needs no list that goes stale.
- With a read-only root, the volumes under test stay writable. Docker still
  lists changes and reads files, so finding where data went works as before.

## Creating and cleaning up

- Creating a container or a volume is never cancelled. Docker would finish it
  after the cleanup had already looked for it, and it would stay behind.
- Cleanup also runs when the run was interrupted. It uses a context that keeps
  the values of the run but not its cancellation, with its own time limit.
- Containers are removed by name, and the removal is set up before the
  container is created. So it also covers a container that was created just as
  the run was interrupted. A container that does not exist is not an error.
- Removing a container also removes its anonymous volumes.
- The first container is removed before the second one starts, and again at the
  end. The second time is for runs that stop halfway, and does nothing otherwise.
- Every resource has the label `io.github.phuoctmse.momus`. `momus clean` finds
  what to remove by that label, whatever its value. The value is the client's
  `Owner`. momus always uses the same one, and only the end-to-end tests set it.

## Readiness

- Readiness is, in this order: the `-ready` command, the image's `HEALTHCHECK`,
  or staying up for the `-settle` time when there is nothing to ask.
- It takes two passes in a row. Some images start a temporary server first, set
  it up, and then restart.
- When the `-ready` command cannot be started, momus asks again. The container
  may have just exited, and the next look at it says so with its exit code.
- A `-ready` command that is not in the image stops the run with an error. It says
  nothing about the image, old or new: the image may well have started. Without
  readiness no other check means anything, and a report full of skips would end
  in exit code 0.
- An image can still exit after it became ready, while momus runs its commands.
  Docker then answers with an error that does not say why. So momus looks at the
  container after the commands, and an exit counts as a failed start, restart or
  start on the old data, with the exit code and the log. If the container still
  runs, the error is a real one and stops the run.

## Logs

- The report shows the last 25 lines of a container that exits. Some images print
  the reason first and advice after it, so a few lines would show only the advice.
  When there are more, the report says that earlier ones are left out.

## Commands without a shell

- `-command`, `-ready`, `-write` and `-read` are split into arguments by momus.
  Images without a shell can then run them. Quotes and backslashes work.
- Docker reports a missing command in two ways: as an error when it starts, or
  as exit code 126 or 127 with a message. Both count as missing. A missing
  command says nothing about the data, so `recreate` and `old data` are skipped.

## Where data goes

- Sizes come from the tar stream of Docker's archive endpoint. That needs no
  shell in the image and no root on the host.
- Anonymous volumes count as outside the volumes under test. They disappear with
  the container too.
- A volume can be mounted inside another one. Docker's archive of the outer folder
  then holds the files of both. momus counts a file only for the innermost mount,
  because that is the volume that keeps or loses it.
- Docker's change list names every folder above a change. momus keeps the top
  of each new tree and the files that were modified in place.
- When three or more things were written in one folder, the folder is reported
  once.
- Some places are expected to be thrown away and are ignored, such as `/tmp`,
  `/run`, `/var/cache` and `/var/log`.

## Ports

- Open ports are in `/proc/net/tcp`, which shows the network of the process that
  reads it. The host's `/proc` is out of reach when Docker runs in a VM, and the
  image may have no program to read a file. So momus starts a second container in
  the network of the first one, with its own small program.
- That container uses the image under test, because it is already there. Only the
  file system is used: the entrypoint, user and health check are replaced. The
  program is copied in before the start. The first container is not touched.
- The program runs as nobody, without capabilities, and gets no mounts.
- It is about 270 bytes of machine code, written in assembly in
  `internal/engine/sockets/`. A Go program would add over a megabyte for each
  architecture. The built files are committed because `go install` runs no
  assembler; CI builds them again and compares.
- It stops with an error when `/proc/net/tcp` cannot be read. `tcp6` may be
  missing, when IPv6 is off.
- No table, an error, another architecture or more sockets than fit in the output
  limit mean that the ports are unknown. The check is then skipped.
- The log driver is always `json-file`, because some others cannot be read back.
- Loopback sockets are left out because other containers cannot reach them.
  Ports from 32768 up are left out because they are usually assigned at random.

## User

- Docker runs the host's `ps` to list the processes. BusyBox `ps` cannot print the
  uid, and Docker then answers with status 500. Only the `user` check is skipped.
- Any other error still stops the run. Status 409, for example, means that the
  container has stopped, and that must not be hidden.

## Writing to old data

- An image can start on old data and read it, but not write to it. This happens
  when it runs as another user. It then loses what is new, often without a
  message, so `old data` looks for it in two ways.
- The first way needs no command. momus lists what the new image wrote on its own
  volume after it was ready, and looks at the same places on the old data. It is a
  break when a place belongs to another uid and only its owner may write.
- That list is made after the new image ran on the old data, so an image that
  changes the owner when it starts is not blamed.
- A file that cannot be written may still be replaced by a new one. So when the
  image changed the folder too, the folder decides.
- momus stays silent when it cannot be sure: a process runs as root, the group or
  others may write, or the uid is not known. It does not see access lists.
- Docker's clock and the clock of momus can differ. The time when an image was
  ready is therefore Docker's start time plus the time momus waited.
- The second way is to run `-write` again, on the old data and on the new image's
  own data. Only a failure on the old data alone is a break: a command like
  `create table` fails on both. The old image does not run it again, because that
  would change the data before the new image reads it.
- Some images answer before they save, so the second way alone is not enough.
- An image that is killed only when it stops on the old data gets a note. It may
  fail to save, or still be busy with converting the data. When there is already a
  note about what it reads, both are shown.

## Data that -read prints

- The new image is compared with itself and with the old one. An image that never
  stored the data shows the same nothing twice, so its own two answers prove
  nothing.
- Nothing where the old image shows data is a break. Another answer is only a
  note: `-read` may print something that differs in every volume, such as an ID.
- Only standard output is compared. A new image often reads the data and warns
  about it on standard error, as PostgreSQL does when the C library changed. That
  is worth a note, not a break. A command that prints its answer on standard error
  alone is compared by that.
- If the old image prints nothing either, the exit code of `-read` is all there is
  to compare.
- Two versions often list the same things in another order. So the lines are
  compared without their order, but a line that comes twice must come twice. The
  same lines in another order are a note that says so, in `recreate` and in
  `old data`. This also holds between the two answers of one image: an image that
  changes only the order still keeps its data.
- White space at both ends of a line does not count. The Docker client already
  trims the whole answer, so an indented line loses its indent when it comes first.
  When nothing but this white space differs, the note says that instead.
- The accepted limit of that: in a nested answer, such as YAML, the indent has a
  meaning. When only the indent of a key changed, so that `a:`, `  b: 1`, `  c: 2`
  becomes `a:`, `  b: 1`, `c: 2`, a real fault is only a note.
- Empty lines do count, because an empty value may be one. An empty line at either
  end of the answer is trimmed, so moving it there or away is still a break.
- On the old data, a line that is missing or a line too many is a break. The report
  names a line that is missing, because the first line of the answer rarely shows
  what is wrong. When the old image printed nothing, any output is a break too.
- The client keeps 64 KiB of an answer, and the rest is cut off before the lines are
  compared. So for a longer answer, another order can still be a break. It then
  names a line that may only be cut off. A `-read` that prints less avoids that.
- The accepted limit of ignoring the order: a real fault is only a note when the
  order itself has a meaning, as in a queue or after `ORDER BY`. The same goes for a
  key and its value on different lines: `a`, `1`, `b`, `2` that becomes `a`, `2`, `b`,
  `1` has the same lines. A `-read` that prints the key and its value on one line
  avoids that.

## Shutdown

- An image counts as killed when it exits with code 137 and took the whole stop
  time, less a small tolerance.

## Masking

- Progress lines, errors and check details all pass through the masker before
  they are returned or printed.
- Plain numbers, booleans and values under four characters stay visible, unless
  the variable's name looks sensitive. Hiding every `1` would make the report
  unreadable.
- The password inside a URL is hidden on its own too, both as written and
  decoded. An image often prints the URL with another database name, so the whole
  value is not there.
- That password is taken from the text and not from `url.Parse`. The parser returns
  only the decoded password, and nothing at all for a URL that it refuses, such as
  one with `100%secret`. The image may accept that URL and print it.
- Programs encode differently: `%2f` or `%2F`, `%20` or `+`, and some leave `/` or
  `@` as it is. So a hidden value is compared with the text byte by byte, and each
  byte may be there as it is or as `%` with its hex code. This also hides a plain
  password that the image puts into a URL.
- An `@` or `/` that should have been encoded makes the end of the password unclear,
  and so does a list of hosts that each have a password. momus then hides every
  reading. This can hide a host name too, which is better than to show a
  password. A reading that ends early and is under four characters is left out:
  `P@ssw0rd` would hide every `P`.
- A URL in a list ends where a separator and another `scheme://` follow.
- A password can also be a parameter, as in `?user=app&password=...` or
  `host=db password=...`. The name must end in `password`, `passwd`, `pwd`, `secret`
  or `token`, right before the `=`. The list for the names of variables is not used
  here: it also has `key`, `url` and `auth`, which are common in logs.
- The value goes up to `&`, `;`, white space or a quote, or up to the closing quote.
  A quote with a letter or digit behind it does not end it, as in `it's`. An empty
  value stays visible, and so do `tokens=5` and `wrong password for user`.
- This is done twice. The passwords in the values of `-e` are hidden wherever they
  are printed, unless they are under four characters or a boolean. Then momus hides
  what follows such a name in the output, whatever it is. The value may be cut there,
  too short to hide everywhere, or not come from `-e`. So `use_token=true` in a log
  is hidden too, but the rest of the line stays.
- In the output a value in quotes ends at the end of its line at the latest. A quote
  that was cut off would otherwise hide the rest of the log.
- In `app:password@tcp(db:3306)/shop` the password ends at the last `@` that has `(`
  behind it, with or without a protocol between them. If there is none, as in
  `app:password@/shop`, it ends at the last `@/`. A value such as
  `src:/data@/backup` or `https://web/@/start` looks like that too. So a password in
  the short form must not start with `/`, and in neither form with `//`. Otherwise
  `/data` or the host would be hidden in the whole report.
- Each line of a value with several lines, such as a private key, is hidden on its
  own too. Logs and output are cut to a few lines before they reach the masker,
  so the whole value may not be there. Lines under four characters stay visible.
- Longer values are replaced first, so a value that contains another one is
  hidden whole. Their decoded length counts. Otherwise the encoded first part of a
  password could come before the whole password, and the rest would stay visible.
- momus does not repeat a value that it refuses. A password can stand there by
  mistake, as in `-e PASSWORD:hunter2`, and the masker does not know it. So the
  message for `-e` and `-v` says which one is wrong by its position, and the one for
  `DOCKER_HOST` leaves out the value.
- These secrets can still be shown:
  - one that the image prints in another form, such as base64, a hash or with JSON
    escapes like `\"` and `\u0026`
  - a token that stands in a URL as the user name, as in `https://TOKEN@host`
  - a password under another name, such as `pass=` or `apikey=`, after a colon as in
    `"password": "..."`, or after a space as in `--password ...`, when the image does
    not print the whole value
  - the rest of a password after a `&`, `;`, space or quote that should have been
    escaped or in quotes, also when it is in braces
  - a password in quotes that has a backslash right before a quote, because that may
    be an escape or the end
  - a password behind `=` and a space, as in `password= secret`, because the next
    name in `password= dbname=shop` must stay readable. With a space on both sides
    of the `=` it is hidden.
  - a password in a form like `app:password@tcp(db)/shop` when the user name has an
    `@` or `/`, when the value holds several of them, or when the password starts
    with `//`, or with `/` when `@/` follows it. Without `(` or `/` right after the
    `@`, as in `app:password@db/shop`, it is not found either: a mail address looks
    the same.
  - the start of a secret where the output was cut after 64 KiB
  - a piece of a password in an error, such as `invalid URL escape "%se"`
  - a password under four characters that stands alone
  - a password in a URL that has a separator and `scheme://` in it, because it looks
    like the next URL of a list
  - an encoded value that is not in a URL or a parameter, when the image decodes it
  - one that was typed where an image name belongs: `-e PASSWORD= hunter2 old` makes
    `hunter2` the old image. momus cannot tell a password from an image name, and
    people need to see which image is missing.
  - one in the wrong place that Go's `flag` package or Docker refuses, such as
    `-memory hunter2` or `-user hunter2`: their messages repeat the value
  - one in the path of a `unix://` or `npipe://` address in `DOCKER_HOST`: when Docker
    does not answer there, people need to see which address was tried

## Docker API

- The client covers only the calls momus needs, over a unix socket or, on
  Windows, a named pipe. The host name in `http://docker` is a placeholder, and
  nothing leaves the machine.
- A pipe on another machine is refused, because Docker would then run there. A
  pipe name with a backslash is refused too: Windows does not allow one, and `..`
  in it could lead to another machine.
- The pipe is opened for overlapped I/O. Otherwise Windows lets a write wait for
  a pending read on the same handle, and an HTTP request would hang. It also
  gives deadlines, and closing the pipe ends a pending read.
- Any program can create a pipe with Docker's name while Docker is not running.
  The pipe is opened so that its server sees an anonymous client and cannot act
  as the user.
- A pipe is busy when all its instances are taken. That passes quickly, so momus
  asks again for up to 10 seconds.
- momus sends no input to the commands it runs. So the request never has to be
  half-closed, which a byte pipe cannot do. The answer ends when Docker closes
  the pipe or sends an empty message, and Go reads both as the end.
- The pipe server in the tests returns a bare `os.ErrDeadlineExceeded`. A file wraps
  it, and `net/http` would then take its own deadline for a client that is gone.
- Output of a command and logs are kept up to 64 KiB. The rest is read and
  dropped, so the stream still ends properly.
- When the body of an error answer cannot be read to the end, the part that
  arrived is still the best message there is.

## End-to-end tests

- Every image is built `FROM scratch`, so no registry is needed. Later lines in
  a Dockerfile override earlier ones, so most broken images only add a line.
- Three images break only under a limit. `writes` writes a file outside the
  volume. `root` is root without owning `/data`, so it needs the capability to
  ignore file permissions. `hungry` fills 128 MB, twice the limit in the test.
- Their test has no `-ready` command. `hungry` needs a moment to reach the limit,
  and no command should be starting in the container when it is killed.
- `e2e/fixture` is a tiny data service. Under the name `sh` it stands in for a
  shell and runs the words of `sh -c "..."` as a command.
- `reversed` prints the stored lines from last to first, and `drops` leaves out the
  last one. Their tests store a value of three lines.
- `reader` runs as another user than `shared` and `open`, which write the old data.
  `SHARED` makes the files readable by all, writes one more file at the stop, and
  goes on when a write fails. `open` lets everyone write to the folder, but not to
  the files, so only the `-write` command shows the problem. It changes the mode
  itself, because not every Docker version applies `COPY --chmod` to the folder.
- The tests share one Docker and check that nothing is left behind, so they do
  not run in parallel.
- Two test runs may use one Docker at the same time. Each picks a random owner,
  uses it in its image tags and as the value of momus's label, and looks only
  for leftovers with that value. The client sets the label itself, so it is also
  on what an interrupted run created. Comparing lists from before and after
  would blame one run for what the other creates.
- The owner is kept in an environment variable of the test process, because
  global variables are not allowed.
- The owner is also a label at the top of each image. Without it, equal images
  of two runs would be one image in Docker, and one run could remove it while
  the other is building it.
- The images are removed by name and with `--force`, which accepts names that
  do not exist. So it also works when a build failed halfway.

## Comment check

- `tools/nocomments` uses `go/parser` for Go. The other file types have small
  scanners of their own, because the standard library has none for them.
- PowerShell reads `$a#b` as a comment but `echo a#b` as one word. The check
  refuses every `#` outside quotes there. Put such a word in quotes.
- A `#` in a YAML block scalar is text for YAML, so the check accepts it. This
  includes shell comments in the `run: |` steps of a workflow. Review those.
