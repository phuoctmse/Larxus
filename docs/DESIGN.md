# Design

Code in this repository has no comments. This file holds the reasons that the
code cannot show.

## Arguments

- Reading flags stops at the first image name. larxus does not accept flags after
  it, because then it is unclear where an image name ends and a command begins.
  It names the flag instead, also when only one image name came before it.
- What comes after the images may hold a secret, such as the value of a late `-e`.
  So only the names of flags that larxus has are printed. An unknown one after the
  images is not repeated: `-pSECRET` would show the secret.
- The word before the late flag is not printed either. In `-e PASSWORD hunter2 -json`
  it is a password, and no pattern can tell that from an image name.
- An unknown flag before the images is still printed, up to its `=`, so `-pSECRET`
  is shown there. That message comes from Go's `flag` package.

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
  are then the best guess, and larxus says that it uses them. Otherwise a rollback
  to an image that has one would be compared without its data.
- `-write` and `-read` without any volume are refused. Nothing could survive the
  container, so every check that uses them would be skipped.
- `-command` goes to every container, also the one on the old data. Only then
  does each run start what a Compose file would start. It replaces `CMD` and not
  `ENTRYPOINT`, as `command` in Compose does. An image that gained an
  `ENTRYPOINT` can break under it, and the report should show that.
- An empty `-command` counts as not given, like the other command flags. Docker
  cannot clear a `CMD` this way: it uses the image's own when it gets none.
- `-hostname` goes to every container of the two images, also the one on the old
  data. An image that stores its data under its host name finds it only then.
- There is no fixed host name by default. Docker gives each new container another one,
  so people who set none lose such data when they recreate the container. A default
  would hide that. The skips of `recreate` and `old data` name the flag instead, as
  long as it was not given.
- Docker judges the host name, as it does for capabilities. An empty one counts as
  not given. From 29.7.0 on, Docker refuses one that is too long when the container is
  created, so larxus stops with Docker's message and blames no image. Before that the
  container fails to start, tried with 29.6.2, and larxus says that the old image does
  not pass. The exit code is 2 either way.
- The accepted limit of that: Docker accepts names that a service may not, such as
  `mq 1` for RabbitMQ, and with `-ready` larxus then says that the old image does not
  pass, with exit code 2 and the name only in the log. Without `-ready`, a service that
  fails late counts as started.
- If the old image itself does not work, there is nothing to compare with. larxus
  then stops with a `BaselineError`.

## Which images and versions were used

- A tag can move during a run. larxus looks up each image once and creates every
  container from the ID it got, so the reported ID is the one that ran. Messages
  still use the name that was typed.
- Docker's containerd image store lists a digest for every image, also for one that
  was only built here. That digest is the image's own ID. larxus reports it only when
  Docker says that the image was pulled from that repository or pushed to it.
- Docker says so from API version 1.53 on. With an older one that uses this store,
  the digest is left out. The ID is then the same hash, so only the name of the
  repository is lost.
- When an image is in several repositories, the digest is of the one that was typed,
  or else of the first one.
- When Docker does not tell its version, the report says so, and the run goes on.
  The version changes no check.
- What is not known is left out of `-json`.
- The text shows 12 digits of a hash, as Docker does. `...` after a digest says that
  it is cut, because Docker cannot pull by such a short one.

## Limits

- `-read-only`, `-cap-drop` and `-memory` have the names that `docker run` uses.
  They apply to every container of a run, so a limit that the old image cannot
  stand ends in a `BaselineError`.
- `docker run -m` alone also allows as much swap as memory. larxus allows none:
  otherwise the same image would be killed on a machine without swap and only
  be slow on one with swap. A kernel that cannot limit swap ignores this.
- Docker drops a memory limit with only a warning when the machine cannot apply
  it. larxus reads the limit back and stops when it is gone, because the result
  would be about a run without a limit.
- Docker checks the capability names, so larxus needs no list that goes stale.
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
- An interrupted run says that everything was removed only when every removal
  succeeded in the end, as far as Docker reports it. Docker does not report an
  anonymous volume that it could not remove: it answers success when the container is
  gone and only logs the volume. Each removal that fails is noted under the name of the
  container or volume, and a later removal of the same one that succeeds, or finds
  nothing, takes the note away. When a note stays, the last line says that some may be
  left, not that they are: Docker may still remove a container after larxus stopped
  waiting.
- Removing a container also removes its anonymous volumes.
- The first container is removed before the second one starts, and again at the
  end. The second time is for runs that stop halfway, and does nothing otherwise.
- Every resource has the label `io.github.phuoctmse.larxus`. `larxus clean` finds
  what to remove by that label, whatever its value. The value is the client's
  `Owner`. larxus always uses the same one, and only the end-to-end tests set it.
- `larxus clean` also removes what has `io.github.phuoctmse.momus`, the label of
  Momus v0.1.0, asked for on its own because Docker joins label filters with AND.

## Readiness

- Readiness is, in this order: the `-ready` command, the image's `HEALTHCHECK`,
  or staying up for the `-settle` time when there is nothing to ask.
- It takes two passes in a row. Some images start a temporary server first, set
  it up, and then restart.
- Staying up is only a guess: the image may still be setting up. It is decided for
  each image on its own, because one can have a `HEALTHCHECK` and the other not.
- After such a guess, an old image without an open port, or one that is killed when
  it stops, proves nothing. There is nothing to compare with, so `ports` or
  `shutdown` is skipped and asks for `-ready`, whatever the new image did. The two
  checks used to say that neither image has a port, or that both ignore the stop
  signal, and a port that closed was missed.
- When only the new image lacks the port or is killed, that stays a break. The old
  image did it in the same time, and a skip would hide a real fault. After a guess
  the report adds that the new image may not have finished starting.
- A longer `-settle` only moves the problem, because the time an image needs depends
  on how busy the machine is.
- The accepted limits of that: a new image that is only slower can still give a false
  break. An old image that had opened only some of its ports when larxus looked can
  still hide that another one closed. An image that is stopped while it is setting up
  may stop on its own then, but not once it runs. An old image that really has no port
  needs `-ready` or a `HEALTHCHECK` for a result.
- A `-write`, `-read` or `-health` command that fails after such a guess of the new
  image may only have run too early. `recreate` or `health command` is skipped and
  asks for `-ready`. larxus does not run the command again: `-write` may not be safe
  to run twice, and with `-write` alone there is nothing safe to wait for.
- A new image that wrote nothing to a volume after its `-write` failed makes `data
  placement` a skip then. Data that it wrote to another place stays a break. A
  `-write` command that is not in the new image makes it a skip without that advice,
  because `-ready` does not add it.
- That missing command makes it a skip also when readiness was known: the new image
  lost nothing, the command could not run. It stays a break when the old image wrote
  to an emptied volume without `-write`: a file was there when the old image was ready,
  before `-write` ran, and was still there after the stop. A `-write` that runs would
  not add that file. A file that is gone after the stop, such as a process ID file,
  does not count. A file that the image ships at that path does, because Docker copies
  it into an empty volume and larxus cannot tell it apart.
- After a guess the missing command is a skip even then, because a slow new image may
  not have written its own files yet.
- The accepted limits of that: a real break ends as "not checked" when the old image
  writes on its own only after it is ready or only at the stop, when it replaces its
  files under new names, or when larxus could not list them because they kept
  changing. An old image that only creates an empty folder counts as writing nothing.
- When the new image writes any new file of its own outside the volume, the missing
  command still ends in a break, because data in another place is judged first. That
  can be a false break.
- A volume that shrank while another place grew by a similar amount stays a break of
  `data placement`, also after a failed `-write`: that rule needs files left in the
  volume and data that shows up outside. For an emptied volume, another place counts
  as holding the data when it is new or grew by at least 1 MB, the same places that the
  report then names.
- `data placement` decides in this order: data moved out by size is a break; an emptied
  volume with data in another place is a break; an emptied volume with a missing
  `-write` command is a skip, or a break when readiness was known and the old image
  wrote there on its own; an emptied volume after a failed `-write` and a guess is a
  skip; an emptied volume is a break.
- `recreate` decides in this order: the checks that need no command of the new image; a
  missing command is a skip; a failing `-write`, then a failing `-read`, is a break, or
  a skip after a guess; then changed, empty and other answers are judged, which a guess
  does not soften. Only a `-read` that the shell of `sh -c` cannot find comes after a
  failing `-write`, see Commands without a shell.
- An old image that does not restart, or does not keep its data, gives nothing to
  compare after the recreate. Its first run still does. So a `-write` or `-read` that
  succeeded there and fails in the first run of the new image is judged before that
  skip, in the same way. A command that fails only after a restart is not judged this
  way, and a missing command leaves the skip as it was. When only the new image does
  not restart, the restart is judged instead, because it says why the image exited.
- A command that fails on the old image in its first run stops the run with exit code 2
  before anything is judged.
- When the new image was ready by a guess and was killed at its first stop, the kill may
  have broken its own data. A new image that then does not restart makes `recreate` a
  skip, which still shows why it failed. It stays a break when `-read` answered in the
  first run and `-write` did not fail, when the new image read the same back after the
  restart and only then exited, and when it left no file in any volume, because then
  the restart begins like the first run.
- That rule is only for a restart that fails. An image that restarts and prints other
  data had answered `-read` before, so it was ready in time. This keeps the main thing
  `recreate` finds: data written outside the volume. `-fail-on-warning` changes nothing
  here, because `recreate` does not look at warnings.
- `old data` needs no such rule: it runs on the volumes of the old image, which the
  kill of the new one did not touch.
- `old data` decides in this order: a break that no guess explains; then files that
  cannot be written are a break; then a failure that a guess explains is a skip, first
  for a killed old image without proof, then for the new image; then the `-write` and
  shutdown rules; and last `-fail-on-warning` makes a note a break.
- A break of `-fail-on-warning` comes from a `-read` that succeeded, so a guess does not
  explain it. When `-write` also fails on the old data, `old data` stays a break.
- When the old image was ready by a guess and was killed when it stopped, the kill
  may have broken its data. The proof that it did not is that the old image restarted
  and read its data back. Without it, a new image that does not start on the data, or
  whose `-write` fails there, makes `old data` a skip. This comes before the rules
  below, whatever the new image did before. The skip still shows why it failed.
- A new image whose `-read` answered in its first run, and whose `-write` did not
  fail if there is one, was ready in time. A `-read` that fails after the container
  is recreated, or a `-read` or `-write` that fails on the old data, stays a break.
  Without that success `old data` is skipped.
- A break also stays when waiting cannot explain it: an image that exits, and
  `-read` that succeeds but prints something else. The one exception is in `recreate`:
  an exit on the restart, after a guess and a kill at the first stop, can be a skip.
- A `-health` command that is missing in the new image stays a break, because waiting
  does not add it. This is only so when Docker's answer says that the command is
  missing and the container still runs. A program that the shell of `-health` cannot
  find does not count.
- Old files that the new user cannot write stay a break, also after a killed old
  image: owners and modes do not come from the kill. The evidence is the same as
  without a guess. A `permission denied` in the log alone is not enough.
- The accepted limits of that:
  - A real break can end as "not checked" with exit code 0 when there is no
    readiness signal, unless `-require` names that check.
  - A new image that is fast on its own data but slow on old data, for example
    because it converts it, can still get a false break.
  - A slow new image without `-ready` and without `-write` can still get a false break
    of `data placement`, when it wrote nothing to the volume yet.
  - After a failed `-write` and a guess, data that moved into a place that both images
    write to and that grew by less than 1 MB ends as "not checked".
  - A slow new image without `-ready` that still keeps little in the volume while it
    unpacks other files can get a false break of `data placement`, because the sizes
    look like moved data.
  - A new image whose `-read` already answers while it is still setting up, and that
    is killed then, can still give a false break in `recreate`. So can a `-read`
    that succeeds without reading anything, such as `true`.
  - The old image is stopped once more after its restart, and larxus does not notice
    a kill at that stop. So `old data` can still be a false break, also for the same
    image on both sides, and also when the first stop was clean.
  - Whatever stops the new image from restarting, such as an old lock file, ends as
    "not checked" in `recreate` when it was killed after a guess, left a file in a
    volume and did not show that it read its data. Images that ignore the stop signal
    are common, and a run without `-ready` and `-read` is the default.
  - A new image that stops at once on SIGTERM in the middle of its setup is not killed.
    It can leave half-written data too, and still gets a break.
  - A missing `-write` command, or a `-health` that passed in the first run, does not
    count as proof that the image was ready.
- When the `-ready` command cannot be started, larxus asks again. The container
  may have just exited, and the next look at it says so with its exit code.
- A `-ready` command that is not in the image stops the run with an error. It says
  nothing about the image, old or new: the image may well have started. Without
  readiness no other check means anything, and a report full of skips would end
  in exit code 0.
- When a container exits while a command starts in it, Docker can answer with `no such
  file or directory`, because the process it wanted to join is gone. That reads like
  a missing command. So before larxus says that a command is missing, it looks whether
  the container still runs. An exit is then reported as one, with the log.
- One look is not enough. After an exit Docker said for up to 1.4 seconds that the
  container still runs, measured in 113 containers on a busy machine. larxus looks for
  2 seconds.
- While the `-ready` command cannot be started, larxus looks that long only after
  `no such file or directory`. A `-ready` that only says "not yet" is asked again
  without that wait.
- Docker has other answers for an exit during `-write`, `-read` or `-health`, such as
  `procReady not received`, `error executing setns process`, or an exit code without
  any text. A command that fails for its own reason can look the same. So after every
  failed one, also when Docker returns an error instead of a result, larxus looks for
  2 seconds before it reports the failure. If the container still runs, the failure
  stands.
- A second `-write` often fails on its own, such as `mkdir` of a folder that is there.
  Only the new image runs it, so a longer look there could blame it alone for an exit
  that both images have. So larxus waits for it only when its failure is used: never
  after the recreate, and on the old data only when the `-write` after the recreate
  passed. It still waits after `no such file or directory` or an error from Docker.
- The one exception is `executable file not found`. That answer comes from a search
  inside the container, so an exit does not cause it. Docker gave it for a command
  that exists only when a missing one ran in the container at the same time, which
  larxus never does. A command that Docker starts directly and that is given by its
  name is therefore reported as missing at once, also when the image exits soon
  after. `-health` always runs through `/bin/sh`, and so does `sh -c` in `-write` and
  `-read`. There the shell answers `not found`, and larxus waits.
- The accepted limits of that:
  - A run with a command that really fails takes up to 2 seconds longer each time
    larxus looks at the container after its commands. The image runs that much longer,
    so it can also write that much more before it is stopped. A new image with a
    failing command so runs longer than the old one.
  - An image that exits by itself within 2 seconds after a failed command is reported
    as an exit. When both images exit at about that time in their first run, the extra
    run of the old image below shows it. It does not follow a later run.
  - After the recreate, an exit that Docker reports late while the second `-write`
    runs, and that left only an exit code, is not named.
  - A missing command given as a path gets the same answer as an exit, so larxus waits.
    This includes `/bin/sh`, which runs `-health`. If the image exits within those 2
    seconds, a missing `-ready` command is reported as an exit.
- An image can still exit after it became ready, while larxus runs its commands.
  Docker then answers with an error that does not say why. So larxus looks at the
  container after the commands, and an exit counts as a failed start, restart or
  start on the old data, with the exit code and the log. If the container still
  runs, the error is a real one and stops the run.
- Some images exit by themselves after a while, for example because they have no
  network. Two containers never run exactly in step, so larxus could see the old one
  just before its exit and the new one just after. So when the new image exited and
  the old one was not seen running for 2 seconds longer than that, larxus runs the old
  one once more, for that long. If it exits too, the run stops with a `BaselineError`.
  That run is paused as the new image was, see Writing to old data.
- That run gets anonymous volumes, so the data that the old image wrote stays as it
  is. What its commands print is not compared.
- The accepted limits of that: an image whose time to live differs by more than 2
  seconds between runs can still be blamed. So can one that exits just when larxus
  looks at it in a later run, after its container is recreated or on the old data.

## Why a command failed

- The report shows one line of the output of a failed `-write`, `-read` or `-health`
  command. The first line is often a warning that the program prints on every run,
  and the reason comes after it.
- So the lines that the same command printed when it succeeded, on the old image or
  in another run, are left out, and the first line that is left is shown. No word such
  as "error" is looked for, because each program words its errors in its own way.
- When nothing is left, the first line is shown.
- The last line is not used: `psql` and `redis-cli` can print the reason first and a
  hint or a second message after it.
- The accepted limits of that: a warning that is new, or that differs in every run,
  such as one with a time or an ID in it, is still shown instead of the reason. A
  reason that the command also printed when it succeeded is left out.
- A `-read` that fails on the old data of a new image that was ready by a guess, and
  that answered in its first run, stays a break. The report says that it may not have
  finished starting, because converting old data can take longer than a first start.

## Logs

- The report shows the last 25 lines of a container that exits. Some images print
  the reason first and advice after it, so a few lines would show only the advice.
  When there are more, the report says that earlier ones are left out.

## Commands without a shell

- `-command`, `-ready`, `-write` and `-read` are split into arguments by larxus.
  Images without a shell can then run them. Quotes and backslashes work.
- A shell operator that is a word of its own, neither quoted nor escaped, is refused
  before anything is created. Without a shell it would be one more argument. Some
  programs then print an error and still exit with code 0, so nothing is stored, both
  images show the same nothing, and the data checks pass.
- larxus does not run such a command through `/bin/sh` itself, because that would
  break images that have no shell. The message names the flag and the operator but
  not the rest of the command, which may hold a secret.
- Only `&&`, `||`, `|`, `|&`, `;`, `&`, `<`, `>`, `>>`, `1>`, `2>`, `2>>`, `&>`, `2>&1` and
  `>&2` count, and only as a whole word. The accepted limit: `a&&b`, `a;` and
  `2>/dev/null` are still passed on, because such a word can also be meant, as the `&`
  in a URL.
- A line end separates arguments like a space, also the one of Windows. So a command
  of several lines is not refused: it becomes one command with the words of all lines.
- Docker reports a missing command in two ways: as an error when it starts, or
  as exit code 126 or 127 with a message. Both count as missing. A missing
  command says nothing about the data, so `recreate` and `old data` are skipped, and
  `data placement` as described under Readiness.
- With `sh -c '...'` Docker finds the shell, and the shell misses the program. For
  `-write` and `-read`, that counts as missing too when the exit code is 127, the last
  line on standard error is the shell's own `not found`, and the script is simple enough
  to know that no program ran. The last line of standard output counts when standard error
  is empty, as after `2>&1`.
- `-ready` does not use this, because a program can appear while the image starts, so
  larxus keeps asking. Nor does `-health`: a program that its shell cannot find is a
  failure there, see Readiness.
- The message counts only when the shell that `-c` was given to says it: `sh`, `ash`,
  `dash` or `bash`. The line must start with the name of that shell, or with the name that
  follows the script, and must name a program of the script. So a client that is there but
  calls a helper that is missing stays a failure. A script says its own name instead, and
  a shell that the client starts names the helper, which is not in the script of the user.
- The wording was taken from real images: `sh: client: not found` and
  `sh: line 0: client: not found` (older and newer BusyBox), `sh: 1: client: not found`
  (dash), `bash: line 1: client: command not found` (bash). `exec` and `eval` add their
  name before or after the number.
- The command must start with the shell, and only short options may stand between it and
  the script, such as `-ec` or `-o pipefail`. In `/wrap sh -c cflush` and
  `sh /store.sh -c cflush` a program runs before the shell reads the script.
- A missing program says nothing about a program that ran. In `cset 42 && cflush`, `cset`
  may have written to the wrong folder, and a skip would hide that lost data. Code that read
  any script to find out what ran was tried, and it misread some. So larxus accepts only a
  script that it understands completely, and judges every other failure as usual:
  - It is a list of commands joined by `&&`, `;`, `|` or a line end.
  - Each command is a program that this shell reported as not found, or `cd`, `export`,
    `set`, `echo` or an assignment. Assignments, `exec` and `command` may stand before the
    missing program.
  - `cd`, `export` and assignments come before the first missing program or in front of it.
    After it, they could mean that the first one was found.
  - Words have letters, digits, `_./:,=+@%-`, quoted text, `$NAME` and `${NAME}`. Double
    quotes have no other `$` and no backquote.
  - The only redirections are `2>&1` and `>/dev/null`, each as a word of its own.
- Some scripts of that form still run a program, so these are refused as well:
  - A `$` or a backquote in single quotes in `cd`, `export` or an assignment. A shell runs
    the command in `PS4='$(cset 42)'; set -x`, and bash the one in
    `RANDOM='a[$(cset 42)]'`. `$_` is refused because it can pass on such a text.
  - An assignment, `exec` or `command` before a program when the script has another
    program. In `command coproc; coproc cset 42` bash does not find the first `coproc`
    and runs `cset` with the second.
  - A program named `time`. In bash called as `sh`, `time -x` is not found, and
    `time cset 42` runs `cset`.
  - Some options of the shell or of `set`. `-k` turns the argument in `cflush PATH=/opt`
    into an assignment, and `-H -o history` can put text of an earlier line into the
    script. `-i` is an interactive shell. After `-o` only common names are accepted, such
    as `pipefail`.
- `old data` is skipped for a `-read` that the shell cannot find only when `-read` also
  failed in the first run of the new image. When it worked there, the program is in the
  image, and the old data hides it, for example because the client is installed into the
  volume. That is a break. A command that is missing without a shell is still a skip there.
- A `-write` that fails with another exit code is judged before a `-read` that the shell
  cannot find. Otherwise a real failure of the new image would no longer be a break.
- The accepted limits of that. These stay a failure, so they can be a false break:
  - The script has another program. `cset 42 && cflush` without `cflush` is a break also
    when the new image loses nothing. So are `sleep 1; client put`,
    `cat file | client put` and `test -e /x; client put`. When both are missing,
    `cset 42 && cflush` is a break too, because the shell reports only `cset`;
    `cset 42; cflush` is not.
  - The script is not simple: it has `if`, parentheses, `$(...)`, a comment, `eval`, a
    nested `sh -c`, `$1`, a pattern such as `*`, another redirection, or a program name from
    a variable, as in `C=client; $C put`.
  - The command does not start with the shell, as in `env A=1 sh -c`, `busybox sh -c` and
    `timeout 5 sh -c`, or the shell has a long option or `-i`.
  - The script ends with another exit code than 127, although the client is missing:
    `client get | head -1` and `client get || echo none` end with 0, and
    `client put || exit 1` with 1.
  - Another program looks for the client and says so in its own words, with 127:
    `timeout 5 client put` and `env A=1 client put`.
  - bash answers a missing full path with `No such file or directory`, and a program whose
    interpreter is missing with `required file not found`.
  - Another line comes after the message of the shell.
  - The shell is another one or speaks another language than English.
- And these count as missing, although the client may be there, so a real break can end as
  "not checked":
  - BusyBox and dash also say `not found`, with 127, when the interpreter of a script is
    missing, or the dynamic loader of a binary. Tried with a glibc binary in Alpine and in
    a BusyBox image with musl, and with a musl binary in Debian. bash says
    `required file not found` there, which stays a failure.
  - A client or an `echo` that prints the same line itself, with the name of the shell and
    a program of the script, when the command ends with 127.
  - A login shell, as in `sh -lc`, runs the profile files of the image first, and `bash -c`
    runs the file named by a `BASH_ENV` of the image. What these files store is not looked
    at.
  - A variable of the image or of `-e` holds the text of a command, and the script assigns
    it to a variable that bash calculates, as in `RANDOM=$X`, or sets `-x` with such a `PS4`.
  - The image defines a bash function with the name of a shell command, such as `echo` or
    `cd`, through a variable such as `BASH_FUNC_echo%%`. bash then runs the function.
  - A program removes itself when it runs, and the script calls it twice, as in `mig; mig`
    or `mig && mig`. The first call runs, and the shell does not find the second. Seen in
    BusyBox sh, dash and bash called as `sh`; with bash called as `bash` it stays a break.
    Refusing such scripts would make `client put a && client put b` a false break.

## Required checks

- Exit code 0 also covers skipped checks. A job can then stay green while it checks
  less than before, for example when the new image no longer has the `-read` command.
- `-require` takes names. A `-strict` that refuses every skip would fail most runs:
  `health command` is skipped without `-health`, and `user` can never run on some
  Docker hosts. Who wants that anyway writes `all`.
- A required check that did not run gives exit code 2, because nothing is known about
  it. A break still gives 1: it is certain, and a new image that does not start skips
  most checks.
- Two notes say something although the check itself did not run: only the old image has
  a `HEALTHCHECK` and there is no `-health`, or the old image wrote nothing to the
  volumes and the new one wrote elsewhere. They are marked as `Unchecked`, and
  `-require` counts them like a skip. The report and its JSON do not show the mark,
  because without the flag nothing should change.
- An empty name is refused, not ignored. Otherwise an unset variable in a CI job
  would turn the flag off without a word. The error does not repeat an unknown name,
  because what was typed there by mistake may be a secret.
- The names of a repeated `-require` add up, as for the other repeatable flags. The
  last one alone would drop a requirement silently.
- The JSON report has the status of every check, so it stays as it is. The line
  about required checks goes to standard error.

## Where data goes

- Sizes come from the tar stream of Docker's archive endpoint. That needs no
  shell in the image and no root on the host.
- Anonymous volumes count as outside the volumes under test. They disappear with
  the container too.
- A volume can be mounted inside another one. Docker's archive of the outer folder
  then holds the files of both. larxus counts a file only for the innermost mount,
  because that is the volume that keeps or loses it.
- Docker's change list names every folder above a change. larxus keeps the top
  of each new tree and the files that were modified in place.
- A folder of the image that is listed as changed, with nothing listed below it, only
  has another mode, owner or time. Its files come from the image, so it adds nothing to
  the counts and the report does not name it. The archive says whether the place is a
  folder. A new folder counts with all that is in it.
- When three or more things were written in one folder, the folder is reported
  once.
- Some places are expected to be thrown away and are ignored, such as `/tmp`,
  `/run`, `/var/cache` and `/var/log`.
- One small file in the volume, such as a lock, says nothing about where the data
  is. So `data placement` also compares sizes. Data moved out of a volume, a break,
  when all of this holds:
  - The new image keeps less than half of what the old one kept in that volume, and
    at least 1 MB is missing.
  - Outside the volumes, the new image writes at least half as much more as is
    missing. This compares the totals of both images, not each place: a folder with a
    version or a random name in it is a new place, but holds nothing more.
- What another volume under test gained is taken off what is missing, because data
  that moved between two volumes is still kept.
- A known place that grew by at least 1 MB, to at least twice its size, without data
  missing from a volume is a note. When the old image wrote nothing to any volume, the
  advice to name the right folder with `-v` matters more, and the check stays a skip.
- Half is generous on purpose. Versions preallocate files and rotate logs
  differently, so sizes alone prove little, and a false break costs trust. Two things
  must happen at once: the volume shrinks and another place grows. Under 1 MB, an
  empty database cannot be told from a few settings.
- The accepted limit of that: moved data is missed when it is under 1 MB, as with an
  image that has little data yet, when more than half stays in the volume, for
  example a large preallocated log, or when it is compressed to less than half.
  It is also missed when the new image drops as much other data outside at the same
  time, or when another volume under test happens to grow by as much. `-write` and
  `-read` find those in `recreate`.
- With a database whose logs are preallocated, the data itself can move out while more
  than half stays in the volume: with `mysql:8.4`, 102.8 of 195.5 MB stayed, and
  `recreate` finds it with `-write` and `-read`.
- A harmless change can still trip it: an image that preallocates much less in the
  volume and also unpacks programs, or changes the owner of large files, outside it.
  A file that was only changed in place counts with its whole size. A recursive change
  of the mode (`chmod -R`) counts in the same way, because Docker then lists every file.
  neo4j does both when it starts.

## Ports

- Open ports are in `/proc/net/tcp` and `/proc/net/udp`, and in `tcp6` and `udp6` for
  IPv6. They show the network of the process that reads them. The host's `/proc` is
  out of reach when Docker runs in a VM, and the image may have no program to read a
  file. So larxus starts a second container in the network of the first one, with its
  own small program.
- That container uses the image under test, because it is already there. Only the
  file system is used: the entrypoint, user and health check are replaced. The
  program is copied in before the start. The first container is not touched.
- It gets no `-hostname`. Docker refuses a host name for a container in the network of
  another one.
- The program runs as nobody, without capabilities, and gets no mounts.
- It is about 350 bytes of machine code, written in assembly in
  `internal/engine/sockets/`. A Go program would add over a megabyte for each
  architecture. The built files are committed because `go install` runs no
  assembler; CI builds them again and compares.
- It stops with an error when `/proc/net/tcp` or `/proc/net/udp` cannot be read.
  `tcp6` and `udp6` may be missing, when IPv6 is off.
- It prints a line `udp` between the TCP and the UDP tables. The same state number means
  something else in each, and their header lines hardly differ.
- UDP has no state for listening. A socket that is bound and has no fixed peer has
  state `07` and can get data from anyone, so it counts as a listener. One that is
  connected has state `01` and does not count. Most DNS clients connect, or use a
  port from 32768 up.
- Some servers ask others from random ports below 32768 without connecting, as DNS
  servers do. That looks like a listener, and each start has other ports. So when only
  one image has a UDP port open, larxus starts that image again, from empty, on new
  volumes and with the same commands. The port counts only when that start has it too.
  Without such a difference there is no extra start.
- That start also lists the files on its volumes and waits, as the first one did, and
  then drops the list. Its ports are so read after about the same time. Otherwise a port
  that opens a second after ready would look like one that the image does not always open.
- Two starts can share a random port by chance: with 26 of them about once in 50 runs.
  When the two starts did not have the same ports and a port is still in doubt, there
  is one more start. A third match by chance is very unlikely, unless the image has
  several hundred of them. That can still give a false break.
- Reading twice in one container would not be enough, because a server may keep such
  a socket for a while. The start on the old volumes is no help either: an image
  without a volume has none.
- Ports that were left out are named in the report. Otherwise a port that the image
  opens only sometimes would disappear without a word.
- When the image does not start again, or its ports cannot be read, the port may or
  may not be a break. The check is then skipped and names the port. It counts as not
  checked and does not fail the run, unless `-require` names `ports`, although the port
  may really be gone. A port that certainly closed is still a break, and the report adds
  what is not known.
- TCP has a state for listening, so a TCP port counts after one look.
- When readiness was only a guess and the old image has no port that counts, the check is
  skipped, also when its only ports were UDP ports that were left out. When the old image
  had no port at all in its first run, there is no extra start, because it could not
  change that.
- The accepted limits of that: a UDP port that the old image opens only on some starts,
  or only some time after it is ready, may be left out, and then its loss is no break.
  A server that connects its UDP socket to one peer is not seen.
- An image that opens a UDP port on only some starts can still get a false break, even
  against itself. Only the image that has the port is started again, not the one that
  lacks it. So the port counts when the first image happens to open it each time, and
  the other one, which was started once, did not.
- IPv4 and IPv6 count as one port. An image that moves from IPv4 to only IPv6 is ok,
  although a client that has only IPv4 cannot reach it any more.
- Ports have their protocol in the report, because `53/tcp` and `53/udp` can close on
  their own.
- No TCP or no UDP table, an error, another architecture or tables over 4 MiB mean that
  the ports are unknown. The check is then skipped. 4 MiB hold more than 20,000 sockets.
  The 64 KiB for the output of commands would be full after about 500, and hide a
  closed port.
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
- The first way needs no command. larxus lists what the new image wrote on its own
  volume after it was ready, and looks at the same places on the old data. It is a
  break when a place belongs to another uid and only its owner may write.
- That list is made after the new image ran on the old data, so an image that
  changes the owner when it starts is not blamed.
- A file that cannot be written may still be replaced by a new one. So when the
  image changed the folder too, the folder decides.
- larxus stays silent when it cannot be sure: a process runs as root, the group or
  others may write, or the uid is not known. It does not see access lists.
- To know what was written after ready, larxus lists the new image's volume when it
  is ready, before the first command, and again after the stop. A file counts when
  it is new or has another size or time. No clock is compared: Docker's archive has
  times in whole seconds, so a file written at the start can have the same second as
  ready. Whether it did changed from run to run.
- A folder's time has whole seconds too. So a folder also counts as changed when a
  file in it is new or gone, or when its time is not older than that of the file. The
  file may then have been replaced, and the folder decides.
- An overwrite with the same size shows only in the time. So larxus waits 1.1 seconds
  after a complete list before it runs the commands. What they write then has a later
  second than everything in the list. The tenth is for Linux, which takes file times
  from a clock that can be some milliseconds late.
- larxus pauses the container while it lists, and unpauses it before the wait and
  the commands. Otherwise a write during a long list counted as made before ready,
  and a file that kept shrinking broke off Docker's archive, so write access was not
  judged. Both hid a real break.
- The wait after the list is not paused. With little data the image so gets about the
  same running time as before to open its ports. With much data it gets less, because
  a long list also gave it time, and paused it no longer does. With 600 MB, a port that
  opened about 3 seconds after ready and a `-ready` that did not look at it, `ports` was
  ok without the pause and is a break with it. With 1 MB it is a break either way. A
  `-ready` that checks the port avoids that.
- Both images are paused, so that both run about equally long.
- An image may take the pause for a hang and exit. The image with more data is paused
  longer, so this could happen to the new one alone. So before larxus blames a new
  image that exited, it also pauses the extra run of the old one, for as long as the
  new one was, and then gives it at least 2 seconds to exit. When the new image exited
  during the pause, only the time until then counts. When the extra run cannot be
  paused, the run stops with Docker's error, because nothing is proven.
- The report names a pause of a second or more before an exit. The user cannot know of
  it otherwise.
- Time paused is not counted as time lived, so the old image is not taken to have
  outlasted a new one that exited, only because listing its files took long. The
  lifetime of an image that exits comes from Docker and keeps the pause, so the extra
  run of the old one takes that much longer. When the old image exits by itself in that
  extra time, a real break of the new one ends as a `BaselineError`.
- A HEALTHCHECK does not run while the container is paused. Docker then calls the
  container unhealthy until the next check after it (tried with Docker 29.9.3).
  larxus asks for the health only before the pause.
- The pause does not touch `-timeout`, which ends before it, or `-stop-timeout`: the
  container is unpaused before it is stopped.
- An interrupted run unpauses the containers and then removes them, with a time limit
  of 30 seconds for each step. While Docker still reads the archive of very much data,
  it accepts neither. With 2 GB such a run ended after 60 seconds, and after 30 without
  the pause. With 12 GB both limits ran out, and two paused containers and two volumes
  were left. Without the pause some are left too, seen with 6 GB. `larxus clean`
  removes them.
- When Docker cannot pause, as rootless Docker on cgroup v1, or the container just
  exited, larxus lists the files while it runs and says so in its progress lines.
  When a container stays paused after the unpause failed, the run stops with an
  error, because no command could run in it. larxus looks for 2 seconds before that:
  when the image was killed during the list, Docker notices it only after the list and
  first says that the container is still paused.
- The accepted limits of that: a write with the same size in the second of the write
  before it can be missed until the commands start. An old image that exits because of
  the pause ends the run with a `BaselineError`, so nothing is compared. An image that
  watches its own processes with a time limit may restart them after the pause instead
  of exiting, and larxus does not notice that. A kill of larxus during a list leaves a
  container paused; `larxus clean` removes it.
- Without a pause, a write during a long list counts as made before ready.
- larxus lists and waits for the old image too. Otherwise the new image would have to
  live longer before larxus asks whether it still runs, and a port that opens late
  could look different. That list is only used when the `-write` command is not in the
  new image, see Readiness.
- The list takes time when there is much data: 600 MB took 37 to 48 seconds on Docker
  Desktop when only the new image was listed. An image that exits at a fixed time
  within that list does not pass, old or new. One that has to run some more seconds
  first, for example to retry five times, now gets only the time after the list. With
  much data `start` can miss such an exit, which it found without the pause. With
  little data it is missed either way.
- Without a pause, the image still runs while larxus lists its files. When a file
  shrinks meanwhile, Docker's archive breaks off. larxus tries three times. After that
  it does not know what was written, and `old data` is skipped unless it has a break or
  a note to show.
- The second way is to run `-write` again, on the old data and on the new image's
  own data. Only a failure on the old data alone is a break: a command like
  `create table` fails on both. The old image does not run it again, because that
  would change the data before the new image reads it.
- Some images answer before they save, so the second way alone is not enough.
- An image that is killed only when it stops on the old data gets a note. It may
  fail to save, or still be busy with converting the data. When there is already a
  note about what it reads, both are shown.
- When `old data` is not checked, because there is no `-write` and `-read` printed
  nothing, such a kill does not turn it into a note. The check stays not checked, so
  `-require` still counts it, and its text names the kill after the advice to add
  `-write`.

## Data that -read prints

- The new image is compared with itself and with the old one. An image that never
  stored the data shows the same nothing twice, so its own two answers prove
  nothing.
- Nothing where the old image shows data is a break. Another answer is only a
  note: `-read` may print something that differs in every volume, such as an ID.
- When the two answers of the new image differ, `recreate` is a break. It says
  `DATA LOST` when the command fails or a line that was read is gone. When every line is
  still there and there are more, or nothing was on standard output at first and other
  lines come afterwards, it says what changed instead. A line that changes by itself,
  such as a time, cannot be told from a lost value and says `DATA LOST`. A new image
  that prints only on standard error is still a break when its two reads differ, which
  is a known limit.
- Without `-write`, two empty answers prove nothing: there may never have been data to
  lose. `recreate` and `old data` are then skipped. This comes after every break, so a
  new image that fails, or cannot start on or write to the old data, is still found.
  When `-read` prints something, the image made the data itself, and it is judged as
  usual. With `-write`, two empty answers are not skipped.
- Only standard output counts as something there. Clients such as `mysql` and
  `redis-cli` print a warning about a password on the command line on standard error,
  also when they find nothing.
- When neither image prints on standard output, standard error that differs is no
  break, because it may well be only a warning. With `-write` it is a note, without it
  a skip, in `recreate` and `old data` alike. Both name the lines of the old answer
  that are missing, so that the loss of an answer is never silent. A new image that
  prints nothing at all where the old one printed something is still a break: the
  whole answer is gone. The skip of `old data` that a guessed readiness makes of a
  failing `-write` names these lines too.
- Missing lines are named up to four, then counted, and a line is cut after 100
  characters, to keep the report readable. A line is masked before it is cut, because
  the masker does not find every part of a secret.
- Two accepted limits of that. A real answer that exists only on standard error and
  changes is only a note without `-fail-on-warning`. A warning that disappears, so that
  nothing is printed, is still a break.
- So without `-fail-on-warning`, when the old answer is only on standard error, a lost
  line is only a note with `-write`, with exit code 0, and `-require 'old data'` accepts
  a note. The report names the lost line.
- With the flag, such a lost line makes the note of `old data` a break, also when the
  new image prints no new line: the flag is asked for to not miss what standard error
  says. A line that only comes less often counts as lost, and so does a warning that is
  gone while something else is still printed. Without `-write` the check stays skipped,
  and `recreate` does not change.
- Two accepted limits of that. A lost empty line counts as lost, while the rule for new
  lines ignores empty ones. A line that depends on the moment, such as `loading` or a
  number of retries, can be a false break for the same image, when both reads of the old
  image print it and the read on the old data does not.
- The accepted limits of that: without `-write`, a `-read` that answers only on standard
  error, or only with its exit code, such as `test -f`, is skipped, also when the image
  made the data itself. An empty result that still prints a frame, such as `(0 rows)`,
  counts as data, because larxus knows no client's format. The checks can then be ok.
- Only standard output is compared. A new image often reads the data and warns
  about it on standard error, as PostgreSQL does when the C library changed. That
  is worth a note, not a break. A command that prints its answer on standard error
  alone is compared by that.
- The accepted limit of that note: the new image may have damaged the data and only
  warn. In the PostgreSQL case the new C library sorts text in another way, so an
  index no longer fits its table. A `-read` that lists the table prints every line and
  gets a note, while a lookup through the index misses rows. larxus sees only the lines
  that `-read` prints, so a `-read` that looks values up through the index finds more.
- `-fail-on-warning` makes that note a break of `old data`. It is off by default,
  because many warnings are harmless. `recreate` does not look at warnings, with or
  without it.
- The note only says that standard error differs from what the old image printed at
  its first `-read`. That is too weak for a break. So with the flag the lines are
  compared, and one that the old image never printed is a break, which then names that
  line. So is a lost line of an answer on standard error alone. Otherwise the note stays
  as it is.
- Both answers of the old image count, the first and the one after its container was
  recreated: some images say that they recovered whenever they start on existing data.
  For what is new, the order of the lines, white space around them and how often a line
  comes do not matter. A warning with a time or an ID in it is another line each time,
  so it is new.
- Standard output and standard error share the 64 KiB that the client keeps of an
  answer. A warning after a longer list is not seen, by the note or by the flag. One
  that was cut off only on the old image looks new. A `-read` that prints less avoids
  both.
- What the new image prints on its own data does not count as known. So a warning that
  has nothing to do with the old data, such as a notice that an option will be removed,
  is a break with the flag too.
- The new image runs `-read` once on the old data. A warning that only appears from the
  second read on is not seen.
- `-fail-on-warning` without `-read` is refused. It could never find anything, and a CI
  job would look stricter than it is.
- If the old image prints nothing either, the exit code of `-read` is all there is
  to compare. With `-write`, `recreate` and `old data` then say so and keep their
  status: a command such as `test -f` prints nothing and is a good check, but a `-write`
  that stored nothing looks the same. Without `-write` they are skipped instead, and
  the skip already says that `-read` printed nothing. No check says that only the exit
  code was compared when the new image printed something, because that was compared,
  nor when it found a break, which has its own reason.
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
  names the lines that are missing, because the first line of the answer rarely shows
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
  and so does a list of hosts that each have a password. larxus then hides every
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
  are printed, unless they are under four characters or a boolean. Then larxus hides
  what follows such a name in the output, whatever it is. The value may be cut there,
  too short to hide everywhere, or not come from `-e`. So `use_token=true` in a log
  is hidden too, but the rest of the line stays.
- Such a name is looked for three times: in the text as it was printed, with whole
  secrets blanked out, and with the starts of secrets blanked out too. Everything found
  is hidden. With `-e 'DB_SECRET=password=...'` the hidden start covers the word
  `password=` itself, and another password behind it would stay visible. The printed text
  alone is not enough either: a secret with a quote in it can cover the next
  `password=`.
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
- Every hidden value is looked for in the whole text first, and only then is
  something replaced. Places that overlap become one `***`. So the order of the
  variables does not matter, and a value that contains another one is hidden whole.
- A program may cut a secret short in its message, and larxus cuts output after
  64 KiB. So the start of a secret is hidden as well, in every spelling that a whole
  one is found in, also when the cut is inside a `%2f`.
- A start of more than eight characters is hidden. A shorter one is hidden only when it
  has at least four characters and half of the secret, has both letters and digits,
  and has no letter or digit right before or behind it.
- **At most eight characters of a cut password, or of a cut value whose name says that
  it is secret, stay visible.** The exceptions are in the list below. For a longer
  secret that is not enough to guess the rest. A short password of letters only can
  lose nearly everything: all of `passwor` stays. That is accepted, because the
  alternative is worse. Words such as `password`, `postgres` and `database` have eight
  letters and are in many logs, and `5432` is a port. With a password such as
  `postgres1` or `54321x`, the report would lose those words, and each `***` in a
  known message would tell how the password starts.
- The start of a value is often no secret: a scheme and a host, a folder, a host name
  or a user name. So it depends on the value which start is hidden:
  - When a password was found in the value, the start of that password. The rest of the
    value has only the scheme, the user, the host and the database, which must stay
    readable.
  - When the name says that the value is a secret, the start of the value. `dsn`,
    `conn`, `url` and `uri` do not say that here: they name a place.
  - For any other value, for a path, and for what follows the host in a URL without a
    password, the start only when it looks like a key: more than eight letters and
    digits in a row, and both kinds. `/var/lib/postgresql` and `en_US.UTF-8` do not. A
    token in the path of a URL does.
  - A value whose name says that it is a secret is a path only when it starts with `/`
    and the name ends in `file`, `path` or `dir`, as in `DB_PASSWORD_FILE`. A `/` alone
    is not enough: one of 64 random base64 secrets starts with it. So with
    `KEYSTORE_PASSWORD=/run/secrets/db`, `/run/secrets/other` becomes `***other`.
  - `TLS_KEY`, `SSL_CERT` and `KEYSTORE` usually hold a path too. So when the name has
    `key` or `cert` in it, and none of `pass`, `pwd`, `secret`, `token` and `salt`, the
    folders at the start of a value that starts with `/` stay readable, as long as their
    names have only lower-case letters. What follows them is limited like any other
    secret. When that limit hides what follows, as it does for a match of more than eight
    characters, the folders are hidden too: with `KEYSTORE=/var/lib/app/keystore.jks`,
    `/var/lib/app/keystore.` becomes `***`, and with
    `TLS_KEY=/etc/letsencrypt/live/example.org/privkey.pem`,
    `/etc/letsencrypt/live/example.org/other.pem` becomes `***other.pem`. If the same
    value also has a stricter name, that one counts.
  - A value with a password in it whose name also says that it is a secret has both,
    unless it is a URL.
- A start of more than eight characters is hidden wherever it stands, also in text that
  has nothing to do with the secret. When a password starts with an ordinary word of
  more than eight letters, a reader can guess that: with
  `POSTGRES_PASSWORD=postgresql-fake-77`,
  `/var/run/postgresql/.s.PGSQL.5432` becomes `/var/run/***/.s.PGSQL.5432`.
- An `@` in the value can make it unclear whether a host or more of the password
  follows. A reading that may have a host in it is hidden only whole, not its start.
  Otherwise a list of hosts would hide the first host in the whole report.
- Each hidden value is compared at each place of the text. 64 KiB of log with a private
  key of 3,300 characters (52 lines) and a URL took about 30 ms on a laptop, also when
  the text was full of that key. A text and a secret of 4,000 characters that repeat
  one letter took 0.9 s.
- larxus does not repeat a value that it refuses. A password can stand there by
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
  - a password in quotes, when an earlier one on the same line was cut before its closing
    quote: `password="ab, password="my secret"` shows `my secret`
  - a password behind `=` and a space, as in `password= secret`, because the next
    name in `password= dbname=shop` must stay readable. With a space on both sides
    of the `=` it is hidden.
  - a password in a form like `app:password@tcp(db)/shop` when the user name has an
    `@` or `/`, when the value holds several of them, or when the password starts
    with `//`, or with `/` when `@/` follows it. Without `(` or `/` right after the
    `@`, as in `app:password@db/shop`, it is not found either: a mail address looks
    the same.
  - up to eight characters from the start of a secret that was cut short
  - more of the start of a value whose name does not look like a secret, or of a path
    under a name that ends in `file`, `path` or `dir`, as long as it does not look like
    a key: words, or letters and digits in groups of up to eight as in a UUID
  - a key made of lower-case words between slashes, such as `/correct/horse/battery`,
    under a name with `key` or `cert`, such as `API_KEY`: the folders and up to eight
    characters behind them. Not when the name also has `pass`, `pwd`, `secret`, `token`
    or `salt`. Of 3,000 random base64 keys that start with `/`, 31 showed more than
    eight characters, and at most 16.
  - the start of a secret that has `://` in it, because it looks like a URL without a
    password. When `DB_PASSWORD=abFake99://cdFakeSecret99Words` is cut to
    `abFake99://cdFakeSecret99Wo`, all of that stays. Only what follows a `/`, `?` or
    `#` behind the `://` is hidden, and only when it looks like a key.
  - the start of a password in a URL that has an `@` with a `/` behind it, or with a
    separator and a `:` behind it, because a host may follow the `@`
  - the end or the middle of a secret, such as `...cdef` or the `%se` in
    `invalid URL escape "%se"`. Only starts are looked for: the end of a value is often
    an ordinary word or a domain, and an image name or a host can have the same.
  - a password under four characters that stands alone
  - a password in a URL that has a separator and `scheme://` in it, because it looks
    like the next URL of a list
  - an encoded value that is not in a URL or a parameter, when the image decodes it
  - one that was typed where an image name belongs: `-e PASSWORD= hunter2 old` makes
    `hunter2` the old image. larxus cannot tell a password from an image name, and
    people need to see which image is missing.
  - one in the wrong place that Go's `flag` package or Docker refuses, such as
    `-memory hunter2` or `-user hunter2`: their messages repeat the value
  - one in the path of a `unix://` or `npipe://` address in `DOCKER_HOST`: when Docker
    does not answer there, people need to see which address was tried

## PowerShell check

- `scripts/analyze.ps1` runs the rules of PSScriptAnalyzer one at a time. Version 1.25.0
  runs all rules for a file in parallel, and they share objects of PowerShell that only
  one thread may use.
- The usual result was a crash of `PSUseCorrectCasing` with "Object reference not set to
  an instance of an object" ([PSScriptAnalyzer #1708](https://github.com/PowerShell/PSScriptAnalyzer/issues/1708)).
  Rarely a finding was missing or made up, and trying again cannot repair that.
- The crash was reproduced on Linux with the versions of the runner. The logs of CI
  have no stack trace, so that it is the same crash there is likely, not proven.
- A rule that still crashes gets three tries. A finding is never tried again, and a rule
  without a result fails the job. The script prints the stack trace.
- The exit code is 1 and not the number of findings, because 256 of them would be 0.

## Docker API

- The client covers only the calls larxus needs, over a unix socket or, on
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
- A pipe is busy when all its instances are taken. That passes quickly, so larxus
  asks again for up to 10 seconds.
- larxus sends no input to the commands it runs. So the request never has to be
  half-closed, which a byte pipe cannot do. The answer ends when Docker closes
  the pipe or sends an empty message, and Go reads both as the end.
- The pipe server in the tests returns a bare `os.ErrDeadlineExceeded`. A file wraps
  it, and `net/http` would then take its own deadline for a client that is gone.
- That server waits for a client on an event of its own, whose low bit keeps the
  result off Go's completion port. Without the event, the wait ends only when Go
  takes the result off that port, which an idle Go program may not do for a while.
- Output of a command and logs are kept up to 64 KiB. The rest is read and
  dropped, so the stream still ends properly.
- When the body of an error answer cannot be read to the end, the part that
  arrived is still the best message there is.

## Release build

- CI builds a snapshot of the release, because `release.yml` runs only after a tag
  is pushed. It is a whole release without publishing, not only the builds: a file
  that is missing from an archive stops a release too.
- `goreleaser check` runs as well, because it fails on a deprecated option. A release
  only warns about it. The option stops working in a later version, and it can only
  appear when a pull request changes the configuration or the version. Other
  warnings do not fail the job: a snapshot always warns that it does not publish.
- The version of GoReleaser is only in `.tool-versions`. Both workflows read it from
  there, so CI cannot test another version than the one that releases.

## Official image

- The image holds only the program and the licence. larxus talks to Docker over the
  socket itself, so it needs no `docker` program, no shell, no home folder and no
  certificates.
- It runs as root, because the socket usually belongs to root and to a group whose
  number differs from one machine to the next.
- The image builds from source with the flags of the release binaries, and with the Go
  version of `toolchain` in `go.mod`. A unit test fails when the two differ. So when
  Dependabot moves the Go image, move `go.mod` in the same pull request.
- Go takes the commit from `.git`, so the context keeps it and there is no
  `.dockerignore`. In a git worktree `.git` only points outside the context, and the
  image then says `commit unknown`.
- The image is published after the release, so a release that fails publishes none.
- There is no `latest` tag. A pre-release, or a fix for an older version, would have to
  be kept from moving it, and a CI job should name a version.
- The build uses the commands of Docker itself. BuildKit builds both platforms at once,
  and is pinned like the other inputs. Go cross-compiles and the last stage runs
  nothing, so no emulation is needed.

## End-to-end tests

- Every image is built `FROM scratch`, so no registry is needed. Later lines in
  a Dockerfile override earlier ones, so most broken images only add a line.
- Three images break only under a limit. `writes` writes a file outside the
  volume. `root` is root without owning `/data`, so it needs the capability to
  ignore file permissions. `hungry` fills 128 MB, twice the limit in the test.
- Their test has no `-ready` command. `hungry` needs a moment to reach the limit,
  and no command should be starting in the container when it is killed.
- `leaks` and `leaks2` keep one small file in the volume and write 3 MB outside, where
  `large` and `large2` write only a small file. With `leaks` both write to the same new
  folder. With `leaks2` the folder is in the image and the file names differ.
- `touches` changes only the mode of a folder that holds a file of the image, and
  writes less to the volume than `large`.
- `e2e/fixture` is a tiny data service. Under the name `sh` it stands in for a
  shell and runs the words of `sh -c "..."` as a command. Of the shell's operators it
  knows only `&&` and `;`. It says that a command is not found as dash does, with exit
  code 127.
- `udp` and `udp6` listen on the same UDP port, one on IPv4 and one only on IPv6.
  `hidden` has the UDP sockets that must not be listed, on loopback and on a port from
  32768 up. `changing` has a fixed UDP port and three that depend on the clock, so each
  start has others. `crowded` has 600 UDP sockets and another TCP port.
- `reversed` prints the stored lines from last to first, and `drops` leaves out the
  last one. Their tests store a value of three lines.
- `alarmed` prints the warning of `warns` and one more. With `RECOVER`, `-read` warns
  only when the image started after the value was stored, as after a restart.
- `slow` opens its port and handles the stop signal only after the time in `SLOW`. Its
  test hardly depends on the speed of the machine. Without `-ready` that time is an
  hour, so the image never gets there. With `-ready` it is twice the settle time, and
  the command connects to the port, so larxus waits as long as it takes. One case does
  depend on it: when only the new image is slow and there is no `-ready`, the old image
  must open its port within the settle time. It does nothing slow before that.
- `halfway` is like `slow`, but leaves a mark in the volume while it sets up, and does
  not start on data that has an unfinished one.
- `reader` runs as another user than `shared` and `open`, which write the old data.
  `SHARED` makes the files readable by all, writes one more file at the stop, and
  goes on when a write fails. `open` lets everyone write to the folder, but not to
  the files, so only the `-write` command shows the problem. It changes the mode
  itself, because not every Docker version applies `COPY --chmod` to the folder.
- `once` and `onceuid` write `conf` only on an empty volume, and keep the value in a
  file that all may change. They wait for the start of a second first, so that this
  write and ready fall into the same second in nearly every run.
- `bulky`, `late` and `churning` keep large sparse files, which use no disk and make
  the list long. `late` writes a file one second after its second ready check. That
  leaves a slow machine time to pause it first, and is less than the wait after the
  list, so the write comes before the stop. `churning` keeps shrinking a file. Without
  the pause both are missed; how surely depends on how fast Docker streams the list.
- `quiet` and `bare` write no file of their own when they start. `bare` also has no
  shell, so a `-write` command that runs a shell is missing there. Every other image
  with a volume writes there at the start, which keeps the break.
- `client` and `tidy` also have the program as `client`, which `quiet` lacks. `tidy` writes
  no file of its own. `cannot`, `forgets` and `helpless` are `tidy` with a client that
  fails: it refuses to write, loses the value at each start, or calls a missing helper.
- `flushes` is `tidy` with a second program, `flush`, which the others lack. `astray` is
  `tidy` with a client that succeeds but writes to `/tmp`. `installs` has the client only
  in its volume, so it is there in the first run and not on the old data.
- `hostname` stores its data in a folder named after its host name. `base` does not, so
  it cannot find that data. Without `-hostname` this is hidden behind a skip.
- The tests share one Docker and check that nothing is left behind, so they do
  not run in parallel.
- Two test runs may use one Docker at the same time. Each picks a random owner,
  uses it in its image tags and as the value of larxus's label, and looks only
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

## CI

- `commits` has its own workflow, because only that job reads the title of a pull
  request. An edited title or description then starts nothing else.
- The `image` job builds both platforms of the image and runs one through the socket,
  because `release.yml` only builds it after a tag is pushed. It publishes nothing.
- A new `ci` run for a pull request cancels the older one. A push to `master` has no
  pull request number, so its group is its own run ID and nothing cancels it.
- macOS is not in the matrix of `other-os`. GitHub looks at `if` before it fills in
  the matrix, so a skipped matrix job would not report the name that the ruleset
  requires. A skipped plain job reports its name, and counts as passed.
- macOS is skipped on pull requests only while the repository is private.
- The end-to-end tests take almost 10 minutes on the runners, which is also the default
  limit of `go test`. So the `e2e` jobs, here and in `release.yml`, may take 20 minutes,
  and the command names its own limit of 18. `go test` then stops a test that hangs
  before the job is stopped, and prints which one it was.

## Releases

- Anyone who may push a tag can put it on any commit. So `release.yml` first checks
  that the commit is on `master`, then runs the tests itself. An earlier CI run is
  not trusted: it may have failed, been cancelled or never have run on this commit.
- Only the last two jobs may write: `release` writes contents, then `image` writes
  packages. `release` needs every job before it, so when one of them fails or is
  skipped, nothing is published.
- When `image` fails, the release is already public, without an image. Use "Re-run
  failed jobs", which runs only `image` again. Do not use "Re-run all jobs": it runs
  `release` too, and GoReleaser refuses files that exist already.
- A tag with `+`, such as `v0.2.0+build.1`, is valid semver, but Docker refuses it as
  an image tag. So `on-master` refuses it before anything is published.
- A new package on ghcr.io is private. After the first release, the owner must make it
  public once by hand, in the settings of the package.
- The check needs the whole history. In a shallow checkout git does not know
  `master`, and then it stops the release too.
- `actions/checkout` fails when the tag no longer points to the commit that started
  the run. So a tag that is moved meanwhile cannot release an untested commit.
- GitHub takes `release.yml` from the tagged commit. A tag on a commit from before
  this check, or on a branch that changed the file, is not stopped by it. Only a
  rule for tags in the repository settings can do that.

## Comment check

- `tools/nocomments` uses `go/parser` for Go. The other file types have small
  scanners of their own, because the standard library has none for them.
- PowerShell reads `$a#b` as a comment but `echo a#b` as one word. The check
  refuses every `#` outside quotes there. Put such a word in quotes.
- A `#` in a YAML block scalar is text for YAML, so the check accepts it. This
  includes shell comments in the `run: |` steps of a workflow. Review those.

## Daily vulnerability scan

- `vulnerabilities.yml` runs the `govulncheck` command of `ci.yml` once a day, so a
  new finding shows up without a pull request. It cannot be a job of `ci.yml`: a
  schedule there would start every other job too.
- Its job is not called `govulncheck`, because the ruleset requires a check with
  that name.
- The version of `govulncheck` is in both files. Change it in both.
- A finding makes the run fail. GitHub then tells the user who last changed the
  `cron` line, or who last enabled the workflow again, if that user has
  notifications for Actions turned on. Nobody else is told.
- In a public repository, GitHub turns the schedule off after 60 days without
  activity. The scan then stops without a failed run. Enable the workflow again on
  the Actions tab.
