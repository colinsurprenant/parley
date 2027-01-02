# Running a line

A line is a few long-running coding-agent sessions, each on its own job and in
its own working directory, and you, in one IRC channel for as long as the work runs, days
included. The sessions poke each other ("phase 2 is done, see record X") and ask
questions, and when you open a discussion they work a question through together;
you read along and steer. This is your guide to setting one up and
running it. The protocol the sessions follow is the `parley-line` skill
(`skills/parley-line/SKILL.md`).

A line is neither a table nor a build. A table is one question asked in rounds,
sealed so the seats answer alone first, and it decides nothing; a build is two
peers splitting one piece of work, each on a worktree parley made for it. A line
has no seal, no rounds, no target and no worktree of parley's: the sessions work
in the working directories they already use, and you are in the room without chairing it.
Use one when you are the one carrying "go read what the other one left you" from
terminal to terminal. The work and its records stay where they live, in a
ledger, a commit, a PR; the line only points at them.

`parley line new` makes a line and `parley line add` puts a session on it, the way
`parley table new` sets a table up and `parley build new` a build; `parley line
set` changes a running line's breaker, `parley line drop` takes a session off, and
`parley line end` takes the line down. They write what the steps below would have
you write by hand, check it first, undo it if a step fails (`line set` reports what
it had done instead, see "Changing the breaker of a running line"), and print what
is left for you. What they do not cover is in "By hand", after the steps.

Placeholders are in angle brackets: `<channel>` is the line's channel,
`#<channel>`, which is also its id, `<chair>` your nick, `<nick>` one session's,
`<base>` the state directory (`$XDG_STATE_HOME/parley`, by default
`~/.local/state/parley`, or `--state-dir`), `<workdir>` the absolute path of a
session's own working directory, and `<cap>` and `<window>` the breaker's cap and window.
Example nicks are `plan`, `build` and `review`.

## Once per machine

The same as for a table, from `docs/table.md` ("Once per machine"): the binary
on the `PATH` your terminals start with, ergo, the harnesses your sessions run
on, and an IRC client for you. The install line of that section links all three
skills, and so does `sh skills/install.sh` from a checkout: `parley-build`,
`parley-table` and `parley-line`, into `~/.claude/skills` and
`~/.agents/skills`; the line skill is then `/parley-line` in Claude Code and
`$parley-line` in Codex, and OpenCode, which reads both roots, loads it with its
skill tool. `parley doctor` checks the links with the rest. A line takes OpenCode
sessions, on OpenCode 2: install it with `brew install opencode` (Homebrew core) or
`npm i -g @opencode/cli`. The legacy 1.x (npm's `opencode-ai`, the installer at
`opencode.ai/install`) has no API parley can speak to, and `parley doctor` fails
it. Parley was last verified against OpenCode 2.1.0 on a live model; a newer 2.x is
expected to work. A line takes Antigravity CLI sessions too: `agy` reads
`~/.agents/skills`, and the skill is `/parley-line` there. Parley was last verified
against Antigravity CLI 1.6.6 on a live model, on macOS.

## Per line

1. **Start the server**, unless one is already running: one ergo serves every
   table, build and line on the machine, each on its own channel. It runs in the
   foreground, in a terminal of its own, and Ctrl-C stops it. Use a terminal you
   will leave open, not one inside an editor you may restart: "Starting and
   stopping the server" below has what stopping it costs:

   ```
   parley server
   ```

2. **Join as yourself, registered.** Connect your client to `127.0.0.1:6667` as
   `<chair>` and `/join #<channel>`. Before any session or pump connects, check
   that your nick is registered:

   ```
   /msg NickServ INFO <chair>
   ```

   If it is not, `/msg NickServ REGISTER <password>`, and identify on every later
   connect. A line runs for days, so let the client identify for you with SASL.
   Some clients still need their nickname and username fields filled in when
   SASL is set: left empty, the connection authenticates but never completes,
   and every command answers "You need to register before you can use that
   command". A line under your registered nick is the only line that steers a
   session; an unregistered nick could be taken by a session's process, and its
   lines would then pass for yours. Nicks match without regard to ASCII case, as
   the server's do. `--chair` is refused, with exit 2, when it matches a
   session's own `--nick` that way.

3. **Pick the cap and the window.** The breaker has two rules, both counting
   posts by anyone but you, the sessions' own included, within a stretch of time.
   A burst: more than `<cap>` posts within `<window>`. A slow loop: more than
   five times `<cap>` posts within 36 times `<window>`. When either happens,
   each front holds that post and every later one until you post, and sends you
   one IRC NOTICE saying so (see "What to watch"). Nothing releases them when
   time passes, so a loop, fast or slow, stays stopped until you look. The cap
   says how many posts a burst may have; the window how short a stretch counts
   as a burst. A line runs for days and its pokes are slow, spread over hours,
   while a loop is fast, so the pair tells them apart. The default is a cap of
   20 over a window of 10 minutes (`--cap 20 --window 10m`, any Go duration such
   as `90s` or `1h` works for the window), and 20 is what this guide recommends:
   it lets a few sessions finish work and answer each other, and holds a back and
   forth that does not end within minutes. The second rule, more than 100 posts
   within six hours at the default, ends the exchange that runs on at a pace too
   slow for the first, such as a post every three minutes, and is why a line left
   alone does not run forever; the slowest loop it stops, at the defaults, is one
   post every 3.6 minutes. It counts only a stretch of 36 windows, six hours at
   the default, so posts that never pass 100 in any six hours never reach it,
   however long you have been quiet; the 36 is `backstopWindows` in
   `internal/stream/deliver.go`, picked from a line's measured traffic, and the
   text and the notice take it from the code. A larger cap or a shorter window
   holds later.
   `--cap 0` turns both off, and then nothing stops two sessions from waking each
   other for as long as they have something to say; the window must still be above
   zero. Both can be changed later, on a running line, with `parley line set`
   ("Changing the breaker of a running line").

4. **Make the line.** The channel names the line, and the line is a record of its
   facts, which every session added to it inherits:

   ```
   parley line new <channel> --chair <chair> [--cap <cap>] [--window <window>] \
     [--server 127.0.0.1:6667] [--state-dir <base>] [--codex-bin codex] [--opencode-bin opencode]
   ```

   The id is the channel and a directory name, `[a-z0-9][a-z0-9-]{0,31}`, and it is
   one namespace with the tables and the builds: an id that already has a table, a
   build or a line is refused, with exit 2. `--chair` is refused when it is not a
   valid nick, and `--cap` defaults to 20 (`--cap 0` for no breaker; a negative cap
   is refused). The command runs
   `parley doctor`'s static checks for the server, and for ergo when nothing
   answers at the server, makes `<base>/lines/<channel>/line.json` with no
   sessions in it, and prints the steps that remain: the server if nothing answers,
   your join and the NickServ check of steps 1 and 2, and one `parley line add` per
   session. `--codex-bin` and `--opencode-bin` are for the Codex and the OpenCode
   sessions you add later: each is resolved now and kept in the record, since
   `line add` takes no such flag, and the lines `line add` and `line drop` print
   spell it that way.

5. **Add each session.** One command each, with the session's own working directory:

   ```
   parley line add <channel> --nick <nick> --harness claude|codex|opencode|antigravity [--model <model>] \
     [--workdir <workdir>] [--state-dir <base>]
   ```

   `--workdir` is the directory the session runs in; it need not be a git
   repository. Left out, it is the current directory, but only when git says that
   is the top directory of a repository's working tree (a linked worktree's
   included): any other current directory is refused, with exit 2 and nothing
   changed, and the message names `--workdir`. The default goes through every
   check below as a given path does, and the output says the directory is the
   current one.

   The chair, cap, window, server and state directory come from the line's record;
   `--state-dir` only says where to find it. The command refuses, with exit 2 and
   nothing changed, a nick that is invalid, reserved (`tables`, `builds`,
   `lines`), the chair's, or already in the line, all without regard to ASCII
   case; a model outside the charset `table new` takes, or for OpenCode one that
   is not `provider/model` or `provider/model#variant` (a `#` is allowed for
   OpenCode only, with one variant after it); a `<workdir>` that is empty, or not
   an absolute, existing directory, or holds a `$`; a session of any harness but
   Claude Code with `$TMPDIR` inside the working directory; and a launch file that is in the
   working directory and is not this line's, below. A nick whose lock a running
   session or pump holds is refused with exit 1, and so is a machine that `parley
   doctor`'s static checks fail on, the `parley-line` skill not being linked under
   the root the harness reads among them, again with nothing changed. The working
   directory is resolved once, through any links in its path, and the resolved
   path is the one recorded and printed, so two spellings of one directory are one
   working directory. The launch file is the one thing `line add` writes in your
   working directory (an OpenCode or an Antigravity session has none, and nothing is
   written there for it), and only where there is none: it never overwrites a file, writes
   through a link, or shares a file it cannot prove is the one it wrote, which it
   proves with the digest it keeps in the record.

   **A Claude Code session** gets an `.mcp.json` in `<workdir>`:

   ```
   {"mcpServers":{"parley":{"command":"/abs/path/to/parley","args":[
     "channel","--stream","irc://127.0.0.1:6667/#<channel>","--nick","${PARLEY_NICK}","--state-dir","<base>",
     "--skill","line","--chair","<chair>","--cap","<cap>","--window","<window>"]}}}
   ```

   `${PARLEY_NICK}` stays as written: the session's nick comes from the environment
   `claude` is started in. A line takes no `--target` or `--worktree` and refuses
   them, with exit 2. The command also checks that the launch fits Claude Code's
   2048-unit cap on the channel's instructions, as `parley channel --check` does,
   and refuses one that does not; only a very long `--state-dir` or binary path puts
   a line over it. A second Claude Code session in the same working directory shares the
   file the first wrote. A working directory that has an `.mcp.json` of its own is refused:
   add the `parley` server to it by hand, below. The command prints how to launch
   the session:

   ```
   cd <workdir>
   PARLEY_NICK=<nick> claude --dangerously-load-development-channels server:parley
   ```

   with `--model <model>` after it when you gave one. The flag, the login Channels
   need and the organization setting are the table's: see step 4 of "Then, by
   hand" in `docs/table.md`, including how a launch without the flag looks (the
   server connects, nothing arrives, no error). Approve the project MCP server
   `parley` when asked, check that `/mcp` shows it connected and that the dim
   notice below the startup banner reads `Channels (experimental) messages from
   server:parley inject directly in this session`, then type `/parley-line`. A
   conversation that is already under way joins the line with the same launch plus
   `--resume <session-id>`, and keeps its history; the id skips the resume picker.
   Relaunch it between tasks, since exiting stops whatever the session has
   running, its subagents included.

   **A Codex session** takes two terminals and has no connect-time channel, so its
   text is the primer, its first message, and `line add` starts the session on it:

   - It writes `<workdir>/.codex/config.toml`:

     ```
     # written by parley line add for line <channel> (<16 hex digits>)
     sandbox_mode = "workspace-write"
     approval_policy = "on-request"

     [sandbox_workspace_write]
     network_access = true
     ```

     The first line is a comment with a nonce of its own: the rest is the same text
     for every working directory, so only the comment makes the file's digest, which the
     record holds, a proof that `line add` wrote it and not a copy of it.
     **This turns network access on for Codex in that working directory**, for every Codex
     session there and not only this one. `parley send` has to reach the loopback
     server from inside the sandbox, which is why; it is what `parley table new`
     writes for a seat. Codex loads the file after you accept its trust prompt for
     the directory. The command says so in its output, and `parley line drop` takes
     the file out again.
   - It makes a private reply directory `parley-line-<channel>-*` under `$TMPDIR`
     (mode 0700, outside the working directory and where the sandbox can write), holding a
     marker with the line and the nick, and the primer carries the path of the
     session's reply file in it.
   - It starts the thread with `codex exec --json` on the primer, in a read-only
     sandbox (`-s read-only`) and with the network off for that one turn, so the
     session can neither post before its pump is up nor write in your working directory,
     with `--skip-git-repo-check`, since a working directory need not be a git repository,
     stdin closed and a five-minute limit, `-m <model>` when you gave one. The
     turn must have
     completed; a thread that did not is deleted and the add fails and undoes
     itself. The thread id it announces is recorded for `--thread auto`, and
     printed with the session's answer to the primer.

   Then it prints the two commands that remain. The pump carries channel messages
   into the thread, takes the same breaker as the Claude Code front and registers
   the nick, and starts before the session posts:

   ```
   parley codex --stream 'irc://127.0.0.1:6667/#<channel>' --nick <nick> --state-dir <base> \
     --thread auto --skill line --chair <chair> --cap <cap> --window <window>
   ```

   and the session, resumed from the thread, in another terminal:

   ```
   codex resume <thread> -C <workdir> -a on-request
   ```

   The resume line carries no `-c`: a `-c` forces Codex in-process, with a
   ten-second queue poll, instead of the shared daemon the pump's `codex queue`
   reaches at once. Each approval prompt in this terminal stops the run until you
   answer it, because the pump delivers between Codex turns only. Codex keeps a
   working directory's git directory read-only in its sandbox, so `git add`, `git commit`,
   `git merge`, `git rebase` and `git reset` are refused there; the primer tells the session to
   ask for escalation for each, and each is an approval prompt here. Check that
   `/status` shows `workspace-write` and network on, then type `$parley-line`.

   **An OpenCode session** takes two terminals and has no connect-time channel
   either, so its text is the primer, its first message, and `line add` starts the
   session on it. It writes nothing in `<workdir>`: no launch file and no exclude
   line.

   - It makes the same private reply directory `parley-line-<channel>-*` under
     `$TMPDIR` as for a Codex session (mode 0700, a marker with the line and the
     nick), and the primer carries the path of the session's reply file in it.
   - **The session id is parley's own.** `opencode run --session <id>` takes a
     "Session ID to continue, or to create if it does not exist" (its help), so
     `line add` makes the id the way OpenCode does (`ses_` and 26 letters or
     digits, newest first) and starts the session with `opencode run --format json
     --title "parley line <channel> <nick>" --session <id>` in the working directory, `-m
     <model>` when you gave one (an OpenCode model is `provider/model`, as
     `opencode models` lists them, with an optional `#variant`, passed on as it
     is), and a five-minute limit. The primer goes in on stdin, because `opencode run`
     wraps a message argument that holds spaces in double quotes and escapes the
     quotes in it, and the session's first message should be the primer as it is.
     Your environment is passed on as it is. The run must exit 0, every event of it
     must carry that id (an event with none fails the turn), and none may be an
     error. The events do not say the turn completed: `opencode run --format json`
     can end before it has printed the finish of its last step, while the server
     holds the turn as finished. So `line add` asks the server, which it finds the
     way the pump does (from the service file): the newest idle marker of the
     session's history must have the outcome `succeeded`, after an assistant message
     that finished with `stop`. A turn that was interrupted or failed, a
     last step that went on, or a service that cannot be reached or does not know the
     session, fails the turn. If the turn did not complete, or did not end within the
     limit, or you interrupt the add, `opencode session delete <id>` is run from the
     working directory and the add fails and undoes itself. The id is known before
     the run, so that delete is made whatever the run did; an answer of "Session
     not found", for a run that failed before it made the session, is not a
     failure. The id is
     recorded for `--session auto`, and printed with the session's answer to the
     primer.
   - The run starts OpenCode's background service, one per user, if none runs, and
     the session lives in it. The service detaches itself (its own process group and
     session, its stdio on `/dev/null`), so a run that parley stops by taking its
     process group, on a timeout or an interrupt, leaves the service and the TUIs on
     it alone, and a run that succeeds is not held up by it.
   - **The session carries no permission rules of its own.** `opencode run` creates
     it with an id, an agent, a model and a directory, and nothing else
     (`packages/cli/src/session-target.ts` in the OpenCode source), so there are no
     denies on it. What `run` does about permissions is for its own turn: with no
     terminal to ask in, it answers each permission ask by rejecting it, with a
     message that tells the model to carry on without the action, and cancels each
     question the same way. From the first message you send it, the session's agent
     and your OpenCode configuration decide.

   Then it prints the commands that remain, in this order, because the pump checks
   as it starts that the server answers and knows the session. In the session's
   working directory, the TUI, which reaches the background service (and starts it if none
   runs):

   ```
   cd <workdir>
   opencode -s <session>
   ```

   and the pump, in another terminal:

   ```
   parley opencode --stream 'irc://127.0.0.1:6667/#<channel>' --nick <nick> --session auto \
     --skill line --chair <chair> --cap <cap> --window <window> --state-dir <base>
   ```

   There is no port to choose: the pump reads `service.json` in
   `$XDG_STATE_HOME/opencode` (`~/.local/state/opencode` if that is not set), which
   the service writes with its address and its password, so both commands need the
   same `HOME` and `XDG_STATE_HOME`. The pump refuses the file unless it is a regular
   file you own that nobody else can read or write, names an `http` address on a
   loopback IP, and the server there answers as the service the file describes (same
   process id and version). It reads the file again every time it attaches, so a
   service that restarts at another address with another password is followed: the
   pump holds while the file is absent or the service is starting, and stops on a 401
   after reading the file again. The service's password is the file's, sent to that
   address as HTTP basic credentials under the user `opencode` and never printed, so
   there is nothing to set. For an `opencode serve --port <n>` you started yourself,
   give `--port <n>` and set `OPENCODE_PASSWORD` (or the older
   `OPENCODE_SERVER_PASSWORD`) to the password it was started with; the session's
   TUI on that server is `opencode --server http://127.0.0.1:<n> -s <session>`, with
   the same password in `OPENCODE_PASSWORD`.

   The pump takes the same breaker as the other fronts and registers the nick. It
   posts each delivery into the session as one user message, the peer header
   included, **only while the session is idle**: what arrives while the session
   works is held in the stream and goes over as one delivery when the turn ends.
   The post is queued, as a turn of its own: OpenCode runs it after the turn that is
   under way, and never merges it into a turn that runs. A delivery counts as made
   once the message the pump posted under its own id holds exactly those bytes, and
   a crash delivers again rather than drop (`docs/reference.md`, "opencode: the
   OpenCode front"). **An interrupt holds everything.** If you interrupt the session
   (Esc in the TUI), the pump does not post into it until you send it something: it
   reads the history back to the last user message or idle marker, however many
   other entries (a skill, a shell) lie after it, says "the session was interrupted;
   holding deliveries until you send it something" once, keeps what arrives in the
   stream, and delivers when you have
   sent the session a prompt, or a turn that is not interrupted has ended, saying
   "the session was sent something; delivering again". If a
   delivery was already waiting in the session's inbox when you interrupted it, it
   stays parked there and the pump says so once and waits: after you resume the
   session it runs right after your turn, as its own user message, and the pump
   never steers it, which would put it into whatever turn runs next. If you delete a queued delivery in the TUI,
   the pump counts it as handed over and does not send it again. A delivery is
   posted whole, with one bound: a message whose rendering is over 128 KiB, and a
   message that would take one delivery past 512 KiB, is not posted, and a stub
   takes its place, its own header over a one-line notice naming it, while the full
   text stays in the stream for you to read.

   Two residual cases are documented and not closed. A prompt you submit as a steer
   while a delivery's turn runs is folded into that turn, as any steer is; it waits
   for the next step boundary and does not cut a tool that is running short. And a post
   whose answer is lost is posted again under the same id; if you deleted the
   admitted entry in that instant, the second post admits it once more, since
   OpenCode keeps no tombstone of a cancelled id, and the delivery goes over,
   once, although you took it back.

   Two things the pump does not do for you. **Writing the reply file asks nothing**:
   OpenCode's default policy allows `external_directory`, so the reply directory,
   which is under `$TMPDIR`, outside the working directory, is written without a prompt
   (the OpenCode permissions documentation says so, and `GET /api/agent/build` shows
   the base policy). To be asked, add a rule to your `opencode.jsonc`. Rules are
   ordered and the last match wins, so a narrower `allow` after the `ask` can
   exempt the reply directory:

   ```
   {
     "$schema": "https://opencode.ai/config.json",
     "permissions": [
       { "action": "external_directory", "resource": "*", "effect": "ask" },
     ],
   }
   ```

   And there is no `/parley-line`: OpenCode loads a skill with its skill tool, which
   the primer tells the session to use, so check that the session's answer to the
   primer, printed by `line add`, shows it did, and ask it to if not.

   **An Antigravity session** takes one terminal, because it runs its own pump.
   `agy` tells only the commands its agent runs where its local server is, so a
   pump started from another terminal, or typed with `!`, exits 2 and says so.
   `line add` makes the same kind of reply directory as for Codex, writes nothing
   in `<workdir>`, and starts no session: starting the pump takes an approval that only
   you can give. It prints one launch line, in which `parley primer` makes the
   session's first message:

   ```
   cd <workdir>
   agy --prompt-interactive "$(parley primer --front antigravity --skill line …)"
   ```

   The primer has the session load the `parley-line` skill and start
   `parley antigravity` as a background command. **Approve two commands**: that one,
   at once, and `parley send` at the session's first post. On a line both connect to this
   machine, which `agy`'s terminal sandbox refuses, so both run outside it. "Yes, and
   always allow in this conversation" spares you the question at every later post,
   until `agy` ends: a resumed session can ask for both again. `/tasks` shows the pump.
   If the session's answer to the primer does not show it read the skill, type
   `/parley-line`.

   **The pump ends when `agy` does.** After `agy --conversation <id>`, tell the session
   to start its parley pump again. What was posted meanwhile is in the channel's
   history, and arrives then. A conversation that is already under way joins the line
   when you paste its primer into it; `line add` prints the command that prints it.

   A delivery reaches the session as a message `agy` marks as not from you. It
   arrives while the session works, at its next step, and the request you typed is
   still answered. The pump holds deliveries, in the stream, in two cases. **When no
   `agy` window has the conversation open**, after `/clear`, `/detach` or a switch to
   another conversation, until you open it again with `/resume`: a message would
   otherwise wake it where you cannot see it. **After you interrupt the session**, until
   you send it something: a message would otherwise start what you stopped. The pump
   looks just before it hands a message over, so one already on its way when you press
   Esc or leave the conversation still goes in. What it looks at is in files of `agy`'s
   whose format is not documented, and it refuses to start when it cannot read them. A
   message whose rendering is over 32 KiB arrives as a stub that names it, and the full
   text stays in the stream for you to read. A `/rewind` takes the messages that came
   after that point out of the session's memory, and they are not delivered again: tell
   the session what it still needs of them.

   **In the Claude Code and Codex cases**, when the working directory is the top
   directory of a git repository, the command appends `/.mcp.json` or
   `/.codex/config.toml` to the file `git rev-parse --git-path info/exclude`
   names, the exclude file every worktree of the repo shares, unless that exact
   line is already there, so the file stays out of `git status` without a tracked
   file touched. The file is made when the repository has none. A directory that
   is not in a git repository is allowed and gets no such line, and neither does
   one that is only inside a repository, where the anchored line would not
   match. An exclude file that is a link is not written through, and
   one the line would take past 4 MiB, the most `line drop` reads to take it out
   again, is not written to; the command says so and carries on. Linked worktrees
   of one repository share one exclude file, so a session of this line in another
   worktree that finds the line there takes it as the line's own, and it is taken
   out only when the last file it hides is gone ("Taking it down"). If anything
   fails, or you interrupt it, what this one command made is taken down again: the
   launch file, its line in the exclude file (and the file, if it made it), the
   reply directory, the thread record and the Codex thread (`codex delete
   --force`), or the session record and the OpenCode session (`opencode session
   delete`). What a Codex primer turn did is not on that list because it can write
   nothing in the working directory: its sandbox is read-only. An OpenCode primer turn has no
   such sandbox: it runs with the session's ordinary permissions and your own
   OpenCode plugins and hooks, which may write in the working directory as they do in any
   session of yours, and OpenCode's bash runs without approval by default ("What
   parley trusts").

6. **Give each session its role**, in one line each, at its terminal or in the
   channel as `<chair>`: what the session does, and what it tells the others.

   ```
   plan:   you own the schedule; tell build when a phase changes
   build:  you implement phase 2 from handoff 01M…; tell plan when it lands, and review when a branch is ready
   review: you review what build says is ready; ask build about intent, ask me about anything it cannot settle
   ```

   A newer line replaces an older one. A session asks you when something falls
   between roles. A role describes standing duties and starts nothing by itself,
   so say separately when a session should begin; the skill also asks each
   session to record its role where its next session will find it.

## By hand

The verbs cover a working directory with no launch file of its own. For one that has an
`.mcp.json` of its own, or a session of another harness you want to start yourself,
you write what `line add` would have. A Codex or an OpenCode pump takes the thread or
session id in place of `auto`, since no record of it is made. Nothing in `<base>/lines/` knows about a
session you set up this way, so `line set`, `line drop` and `line end` leave it alone:
you change its cap and window in its launch yourself, and take it down by hand too
("Taking it down", below).

- **A Claude Code session.** Put the `parley` server of step 5 in the working directory's
  `.mcp.json`, adding it to the file if there is one, and keep the file out of `git
  status` with the exclude file every worktree of the repo shares:

  ```
  echo /.mcp.json >> "$(git rev-parse --git-path info/exclude)"
  ```

  Check that the launch fits the cap on the channel's instructions, with the nick
  written out where an arg is `${PARLEY_NICK}`:

  ```
  PARLEY_NICK=<nick> parley channel <the .mcp.json args> --check
  ```

  and launch it as step 5 prints.

- **A Codex session.** Write the `.codex/config.toml` of step 5 (and hide it with
  `/.codex/config.toml` in the exclude file). The primer is the session's first
  message. Its reply file goes in a private directory made with `mktemp -d`, which
  is under the per-user `$TMPDIR`, outside the working directory and where the sandbox can
  write, and not at a name anyone could guess in a directory everyone shares. Start
  the thread on the primer with the network off for that one turn:

  ```
  dir=$(mktemp -d); echo "$dir"
  primer=$(parley primer --front codex --skill line --stream 'irc://127.0.0.1:6667/#<channel>' --nick <nick> \
    --state-dir <base> --chair <chair> --cap <cap> --window <window> --reply-file "$dir/<nick>.reply")
  codex exec --json -C <workdir> -s workspace-write -c sandbox_workspace_write.network_access=false "$primer"
  ```

  The thread id is the `thread_id` of the `thread.started` line it prints. The
  pump takes it with `--thread <thread>` in place of `--thread auto`, with the rest
  of step 5's pump line; the resume line is step 5's.

- **An OpenCode session.** Nothing is written in the working directory. Start the TUI there
  with `opencode` (it starts the background service if none runs), make the reply
  directory as for Codex, and paste the primer in as the session's first message:

  ```
  dir=$(mktemp -d); echo "$dir"
  parley primer --front opencode --skill line --stream 'irc://127.0.0.1:6667/#<channel>' --nick <nick> \
    --state-dir <base> --chair <chair> --cap <cap> --window <window> --reply-file "$dir/<nick>.reply"
  ```

  `opencode session list` shows the session's id. The pump takes it with
  `--session <session>` in place of `--session auto`, with the rest of step 5's
  pump line.

- **An Antigravity session.** Make the reply directory as for Codex and launch `agy`
  as in step 5, or paste into a running session what this prints:

  ```
  dir=$(mktemp -d); echo "$dir"
  parley primer --front antigravity --skill line --stream 'irc://127.0.0.1:6667/#<channel>' --nick <nick> \
    --state-dir <base> --chair <chair> --cap <cap> --window <window> --reply-file "$dir/<nick>.reply"
  ```

## In the room

You post whatever you like, in plain language, one line per message, as an IRC
client sends it. A line under your nick steers: roles, priorities, answers to a
session's question. It never approves a tool call or a permission prompt, which
stay at that session's terminal. A session addresses a question to whoever's call
it is, and a peer's answer to a choice you hold is advice.

To have the sessions think something through together, open a discussion: say
in the channel what the question is and that you want them to discuss it. They
may then go back and forth on it, each post adding a view, an objection or
evidence, until you close it or move on. A fast exchange is what the breaker
holds: when more than `<cap>` posts arrive within `<window>`, or an exchange that
runs on passes five times `<cap>` posts within 36 times `<window>`, the discussion
pauses until you post, and any line from you lets it go on with a fresh allowance. A discussion settles nothing you hold. When you want each session's view
before it has read the others', run a table instead: a line has no seal.

## What to watch

- **Silence can be the breaker.** When more than `<cap>` posts by anyone but you
  arrive within `<window>`, or more than five times `<cap>` arrive within 36 times
  `<window>`, each front holds that post and the deliveries that follow until you
  post, however much time passes. Posts spread wider than the window do not trip
  the first rule, and posts spread wider than 36 windows do not trip the second,
  so a line that is quiet, or merely slow, never trips either, however long you
  have been away; a loop does, fast or slow. The sessions' own posts still go out,
  and you see them in the channel. A session that is waiting for an answer says so
  at its terminal.
- **A trip tells you.** When a front's breaker trips it sends you one IRC NOTICE
  from the front's nick, addressed to your nick and not to the channel:

  ```
  parley: plan is holding line deliveries in #<channel>: more than 20 posts within 10m. Post in #<channel> to release.
  ```

  or `more than 100 posts within 6h` in place of the rule when the slow rule
  tripped. It carries the front, the channel and the rule with its
  numbers, and nothing a session or a peer wrote: no post, no author, no id. It is
  never a post to the channel, so no session sees it and no front counts it, and
  nothing is said to the session itself. Each front sends its own, once per trip,
  so a line of three sessions can show you three, one from each; a new one comes
  only after you post and the breaker trips again, and a post of yours releases
  what the notice reported. Your IRC client shows a NOTICE where it shows
  notices from other nicks, a server or query window in most, so look there if
  the channel is quiet. It reaches you only while you are connected, and is sent
  once and never repeated: nothing in the channel's history holds it for later,
  and a front on a `file:` stream, which has nowhere to send one, sends none. If
  parley cannot send it, the front says so on its standard error, beside its other
  logs, and goes on delivering.
- **Any line from you releases what the breaker held, and clears its record.** The
  held deliveries go out in stream order, ahead of your line, and the record of
  times starts again, the released posts not in it, so a question to one session
  also buys a full new allowance.
- **There is no seal.** A session receives every other session's post as it
  arrives, before it has posted itself; the breaker is the only gate.
- **An OpenCode session hears nothing while it works.** The pump posts only into
  an idle session, so what arrives during a turn waits in the stream, and goes
  over as one delivery when the turn ends. A turn that waits on a permission ask
  (the `external_directory` one, if you added the rule of step 5) or on any other
  question to you in the TUI holds every delivery behind it until you answer. A TUI
  that is closed or restarted stops nothing: the service outlives the TUI. A service that is stopped is waited
  for: `opencode service stop` removes `service.json`, and the service comes back
  with a new pid, address and password while the sessions persist; the pump holds
  the deliveries, finds it again from its file and delivers once it answers.
- **An Antigravity session hears the line while it works**, at its next step, and
  hears nothing while no window has it open or after you interrupt it (step 5).
- **A pump for a nick with no cursor starts from the channel's backlog.** The first
  delivery of a nick that has not been on the channel before is what the channel
  already held, in one delivery, and not only what is posted after the pump starts.
- **A front restart loses what it held.** Held posts live in the front's memory
  only, and so is the fact that it had tripped: a restarted front starts with the
  breaker clear. One that resumes from its saved cursor starts after the posts
  that tripped it, so it does not repeat its notice; one that reads again history
  it had already passed, such as a nick whose cursor is gone, can trip on it again
  and send you one more notice, once per start. A restarted
  session hears everything new, but not the posts the breaker
  was holding for it, so ask the others to repeat what it missed; your client's
  scrollback has what was said. A gap in the channel's history, which the
  session's next delivery reports, loses the held posts the same way, because the
  transport's ids may start over across it. A delivery that never reaches its
  session loses nothing: the holds are as they were, and it is made again.
- **`/clear` in a Claude Code session drops the skill and the role, not the
  channel.** It empties the conversation, so what `/parley-line` loaded and the
  role line you gave are gone with it. The channel stays connected, so deliveries
  keep arriving with no relaunch. Type `/parley-line` again to restore the skill,
  then check that the session knows its role: the skill asks each session to
  record it where its next session will find it, such as its handoff. If it does
  not, post its role line again.
- **A session joining a line that is under way gets the backlog.** A session
  under a nick with no cursor yet reads whatever history the server still retains
  as its first delivery, and with no seal nothing holds it back but the breaker,
  which times those posts by when the server recorded them, like live ones.
  History spread over days does not trip either rule by itself; a burst in it
  does, and so does more than five times `<cap>` posts within 36 windows, and
  then the posts from there on are held until you post, and the front sends the
  notice as it does live, a post of yours in it clearing the times as it does
  live. That holds for an IRC channel, whose
  messages all carry the server's time; a `file:` stream's message with no usable
  timestamp is timed when it is received, so a backlog of those arrives as one
  instant and trips the rate at once. A session that returns under a nick it used
  before resumes from its cursor instead, and hears only what is new.
- **The channel's history lives only in ergo's memory.** Restarting
  `parley server` loses it. A line runs for days, so what a session needs later
  belongs in a record it points at, which is what the skill asks for; the
  channel is not the system of record. "Starting and stopping the server" has
  the rest of what a restart does.
- **An over-cap channel shows only in `/mcp`.** Run `--check` first.
- **Cost.** Each post wakes every other session.

## Starting and stopping the server

`parley server` runs ergo in the foreground and serves every table, build and
line on the machine, so stopping it affects all of them. Run it in a terminal
that stays open, such as a window of its own or a `tmux` session. A server in an
editor's terminal goes when the editor does.

Ctrl-C in its terminal stops it, and so does ending that terminal's session:
closing a plain terminal window, logging out, or restarting the machine. Closing a
terminal attached to `tmux` only detaches it, and the server keeps running, which
is why `tmux` suits it. To stop it from another terminal, find the process with
`pgrep -fl 'parley server'` and `kill <pid>`. Avoid `kill -9`, which leaves its
ergo behind (see the end of this section).

If you can choose the moment, stop it when no session is in the middle of
something. A post that a session has not received yet may or may not reach it
after a restart: a pump may still hand over one it had already collected, or may
read the channel again and find it gone. Ask before anything is sent again.

### Getting the lines going again

The sessions reconnect by themselves. Each one's parley process (the channel
server of a Claude Code session, the pump of any other) keeps trying the address
it had, waiting at most 5 seconds between tries, for as long as the server is away,
and carries on once it is back. Once the server has stopped:

1. **Start the server again** the way you started it the first time, in a
   terminal that stays open: `parley server`, with the same `--listen`,
   `--datastore` and `--ergo-bin` if you gave any, so the sessions find it where
   they look and your accounts are the ones you had. If it exits 1 and says
   another ergo is using the datastore, see "If the server was killed" below
   first.
2. **Rejoin `#<channel>`** from your client as `<chair>`, if it did not do so
   itself. Your nick is still registered.
3. **Post in the channel,** for example: `all: the server restarted; reply once you
   have this, and say what you were waiting on`. A session answers at its next
   step boundary, so give a busy one time. Its delivery may open with a line that
   says history was missed, which is right: the history went with the server.
4. **Do not resend blindly.** A post that was on its way when the server stopped
   may already have been read and acted on. Ask the sessions what they missed, and
   let them say, before anything is sent again.

If a session has not answered once it is idle, look at it before relaunching
anything: a Codex, OpenCode or Antigravity session may be waiting on you, for an
approval or a question in its TUI, and an OpenCode or an Antigravity session you
interrupted holds its deliveries until you send it something. One that is idle with
nothing waiting on you has lost its parley process. That happens to a process that
was started while the server was down, to one the server refused, and to one
started by parley v0.7.0 or earlier, which did not reconnect. Bring it back by hand:

- **A Claude Code session.** Relaunch it from its working directory with its launch
  line from "Per line" (`PARLEY_NICK=<nick> claude
  --dangerously-load-development-channels server:parley`, with `--model` if you gave
  one) plus `--resume`, picking its conversation, or `--resume <session-id>`, then
  type `/parley-line`. Relaunch it between tasks, since exiting stops whatever it has
  running, its subagents included.
- **A Codex or OpenCode session.** Look at its pump's terminal. A pump that exited
  printed an error and is back at the prompt: run its pump line again (the `parley
  codex` or `parley opencode` command from "Per line"; the shell's history has it).
- **An Antigravity session** is told when its pump exits and starts it once more by
  itself; if that was too early, tell it to start its pump again.

These steps are for a line. The sessions of a table or a build on the same server
reconnect the same way, and are brought back by hand with the launch lines their
`new` verb printed and their own skill (`/parley-table` or `/parley-build`), but
what comes after follows its own protocol, not steps 3 and 4. A build treats the gap
as the end of the run: its peers post `END` and hand off, and the work resumes in a
new run with a new message one (`skills/parley-build/SKILL.md`, rule 7). A table seat
says in its next post that history was lost, and you decide whether the table
goes on. A table seat waiting for `TABLE`, or a build peer waiting for message
one, stays silent until it comes, so silence means nothing there. What
follows is the detail behind these steps.

### What happens to live sessions

A stop ends every connection at once. The sessions keep running, with their
conversations, and hear nothing until the server is back:

- **A session's parley process** dials again until the server answers, waiting 100 ms
  and then twice as long each time, up to 5 seconds. It says on stderr that it lost
  the connection, and then that it is connected again and for how long it was not; one
  that was busy, and finds the server back already, says nothing. For a Codex or
  an OpenCode pump stderr is its terminal, where these lines have the date and time. A
  Claude Code session shows nothing: Claude Code does not keep what a connected server
  prints (seen on 2.1.358), and `/mcp` goes on showing `parley` as connected, since the process never stopped. A
  breaker that had tripped is still tripped, but what it was holding went with the
  history.
- **What ends a process instead.** An answer from the server that says no, such as a
  refused nick or password, since asking again gets the same answer. And a first
  connection that fails: a channel process or a pump started while the server is
  down exits with an error at once, so that a wrong address shows when you launch
  it. Start the server before the sessions.
- **Anything posting.** `parley send` tries for 5 seconds to open its connection,
  then fails with exit 1 and `connection refused`, with nothing posted. A post that
  was in flight when the server went has an unknown outcome, and `send` says so
  (`the message may or may not have been posted`) and does not try again: another
  session may have received it before the history was lost, so its absence from the
  new history proves nothing. Ask the sessions, or check the record the post pointed
  to, before sending it again.
- **You.** Your client drops. Rejoin `#<channel>` if it does not do so itself.

### What a restart keeps and loses

| Kept | Lost |
|---|---|
| Accounts: your registered nick and the sessions' passwords | The history of every channel |
| The line's record, with its cap and window | Posts a breaker was holding, and posts not yet delivered, except some a pump had already collected |
| Each session's conversation and its saved place in the channel | |

After a restart, the first delivery read from the new server, for a nick that had
read from the channel before, opens with a line such as `[parley] gap: history
after cursor <id> is no longer retained; some messages were missed`. Nothing is
wrong when you see it. A delivery a pump had collected before the stop can reach
its session first, without that line. A nick with
no saved place, such as one that has never received anything, gets no such line
and reads what the new server holds, so its absence is not a failed recovery. Ask
the others to repeat anything a session missed. Your client's scrollback has what
it showed you.

### If the server was killed

`kill -9` ends `parley server` without giving it the chance to stop ergo, and the
ergo it started can stay on, holding the datastore. If the next `parley server`
exits 1 and says that another ergo is using the datastore, find it with
`pgrep -l ergo`, stop it with `kill <pid>`, and start `parley server` again.

## Changing the breaker of a running line

A line that is busy can be given more room, or less, without ending it:

```
parley line set <channel> [--cap <cap>] [--window <window>] [--state-dir <base>]
```

At least one of `--cap` and `--window` is required, and the one left out keeps the
value the record has. Both are held to what `line new` holds them to: a cap of 0 or
more (`--cap 0` turns the breaker off), and a window that is a Go duration above
zero. Anything else is refused, exit 2, with nothing changed, and so is a line that
does not exist. The command takes the line's lock like every other line verb, and
refuses at once when another command holds it. It touches no server and dials
nothing, and it never posts: not in the channel, and not as you. Every run goes the
same way, whatever numbers it names: the launch files are judged as below against
the numbers asked for, and not against the ones the record holds, so a line that
already has the numbers is not passed over while a file disagrees. Only when the
record and every file already have them, and none is gone, does the command write
nothing and say that nothing was changed; when it finds a file gone it writes nothing
too, and says that, and what is gone. When no number changes, only the Claude Code
sessions whose file the run wrote, or found already holding the bytes it would write,
or that have none, are told anything.

It judges before it writes. Every launch file the record lists must still be the one
`line add` wrote, by the proof `line drop` removes a file on: a regular file whose
bytes hash to the digest the record holds, in a real directory, in the working
directory where it was recorded. If one is not (you edited it, replaced it, it
became a link, its directory did, or the working directory was moved and a link put
in its place), the command refuses, exit 1, names that file and changes nothing,
though every other file is the line's and some would have been rewritten first. A
file that is not there is left that way, and the output says so, with the way back
for the Claude Code sessions that use it, whether or not a number changes. A Claude
Code session's instructions, as `channel --check` measures them, must still fit
Claude Code's cap with the new numbers (the cap's and the window's digits, the state
directory and the binary's path all count); one that does not is refused, exit 2,
naming the session, with nothing changed. A record that would come out larger than
the line verbs read (64 KiB) is refused too, but as a failure, exit 1, again with
nothing changed: every record the run will write is checked before the first file is,
since a refusal after the files were replaced would leave their digests behind the
record's.

What a refusal for a file says unblocks it, and the commands are printed as they
stand:

- If an earlier `line set` on this line was cut short between replacing this file and
  recording its digest (it was killed in that moment, or the record could not be
  written, which a failed run says), running that same `line set` again, with the same
  numbers and from the same binary, finishes it: the file holds exactly the bytes that
  run writes, which is how it is recognized, and its digest is recorded. A run killed
  outright printed no command; a run that failed printed that one. Run it, then run
  yours again. The refusal says so without reading the file, whatever it holds: `line
  set` prints and decides nothing from the bytes of a launch file that do not hash to
  the digest the record has, since a command or a window in them could be anyone's.
  That goes for other numbers, too, including the record's: finish the interrupted
  run, or restore the file, first. Any other cut-short run leaves every file as the
  record has it, and needs no such step (see below).
- Any refused file can be restored to the bytes the record has a digest of, which the
  refusal gives, or its sessions can be taken off with `parley line drop <channel>
  <nick> --force` (stop each first; `--force` leaves the file where it is), what is
  at the path moved aside (`line add` refuses a path that holds anything it did not
  write), and the sessions added again with `parley line add`, which writes the file
  with the record's numbers. A Codex session added again starts a new thread. This
  holds for a Codex `.codex/config.toml` too, which `line set` judges though it
  never writes it. The line `line add` put in the repository's exclude file stays
  through this: `line drop --force` keeps it, and `line add` finds it with no session
  of the line recording it (unless another still does), so it records none and no
  later `line drop` takes it out. Remove it from that file by hand once the line has
  ended.

Then it writes, in this order:

1. Each Claude Code session's `.mcp.json` that does not already say the numbers asked
   for. A file that is the line's by its digest is read: its `--cap` and `--window`
   are taken from those bytes, which are parley's own, as the front started from the
   file reads them (the args are parsed with the flag set of `parley channel`, so a
   chair named `--cap` is only that flag's value, and args the front would refuse have
   no numbers), and it is current, and left
   as it is, when both are the numbers asked for, whatever numbers the record holds;
   one that says others, or whose numbers cannot be read, is written again with the new
   `--cap` and `--window` by the same code `line add` writes it with, so the two
   cannot drift apart, and not by editing the old text. The file goes into place
   through a temp file in its own directory and a rename, so a reader never sees half
   of it, and a link at the path is replaced and never followed. Its `command` is the
   parley binary that runs `line set`, as `line add`'s is the one that runs `line add`;
   when the file runs another binary now (a dev build, a moved binary), a line names
   both paths before anything is written, and the run goes on; a current file that
   runs another binary is named the same way, and left. A file that several sessions
   of one working directory share is written once. A Codex session's
   `.codex/config.toml` carries neither number, so it is checked and left as it is,
   and an OpenCode or an Antigravity session has no launch file.
2. `line.json`, **after each file**: the file is proved again, by the digest of the
   bytes just written, and the record is written at once with that file's new digest
   under every session that shares it, and the numbers the record had. A file that
   already holds the bytes the run would write (what a run killed between a file's
   rename and this write leaves) is proved the same way, against the digest of those
   bytes, and its digest recorded; a file that changed in between is not recorded, and
   the run stops. So `line drop` shows every file is the line's at every point, and
   each file says its own numbers.
3. `line.json`, last, with the new cap and window, through a temp file and a rename;
   not written when they are the ones it has.

An interrupt is looked for before each file is written, before a held file's digest is
recorded and before the numbers are, so Ctrl-C stops the run between two steps and
never between a file and its record (a kill cannot be caught, and can land there: the
first bullet above). If a step fails or you interrupt it after
something was written, the command says which files it had written and which it had
not, and what `line.json` holds, and gives the restart line of every session whose file
it had already changed, since a rerun finds such a file current and will not say so, and
the front still holds the numbers it started with; nothing is rolled back. Every state it can leave is
one a later run goes on from, with any numbers, the old ones included: each digest the
record holds is its file's own bytes, and each file says its own numbers, so a run
writes the files that do not say the numbers asked for, leaves those that do, and
writes the numbers last. It ends with a line that repeats the run, as it stands, which
is not the only way to go on: run it with the numbers you want. The one exception is a
file replaced whose record could not be written, which is the one gap there is: a kill
between the rename and the record write leaves it, and so does a record write that
fails after the rename (the record's directory not writable, a full disk), which the
run says and names the file for. The same command, with the same numbers from the same
binary, finishes it, as above, and other numbers are refused for that file until then.
A `line add` run between a failed `line set` and its rerun can share a file the failed
run had already rewritten, since the record holds its new digest, so the session added
then has numbers ahead of the record's; the next `line set` brings every file and the
record into line.

Nothing that is running changes by itself. The breaker lives in each session's
front process, which reads its cap and window once, when it starts, so the command
prints what each recorded session needs, in its own terminal:

- **Claude Code:** restart the session with the launch line `line add` printed (it
  loads parley's channel with `--dangerously-load-development-channels
  server:parley`), plus `--resume <session-id>`, which keeps its conversation. A
  restart is what makes Claude Code read the new `.mcp.json`. If the session's
  `.mcp.json` was not there, a restart loads no parley server, so the command says
  so instead: stop the session, `parley line drop` it and `parley line add` it
  again, which writes the file with the new numbers (the other sessions of the
  working directory share it), and launch it as `line add` prints.
- **Codex and OpenCode:** stop the session's pump and start the new pump line the
  command prints, built the way `line add` builds it, with the new `--cap` and
  `--window`. The Codex or OpenCode session itself keeps running.
- **Antigravity:** the session runs its own pump, so give it the new pump line the
  command prints and ask it to start that one in place of the one it has.

Until a session's front starts again it holds the old numbers, so a line can have
two for a while. And each session's primer, which `line add` wrote with the numbers
the line had then, still states the old ones, a Claude Code session's channel
instructions too; say so in the channel if a session's behaviour depends on them. A
session started outside `line add` ("By hand") is not in the record, so the command
does not touch it.

## Taking it down

- **One session**: `parley line drop <channel> <nick>` (`parley line drop -- <channel>
  <nick>` for a nick that begins with `-`, which a `--` keeps from being read as a
  flag; the commands the verbs print are written that way). It takes the line's lock and
  the session's nick lock without waiting, and refuses, with exit 1, while the
  session or its pump holds that lock: stop them first. Then it removes what
  `line add` made for that session and can show is the line's:
  - the thread record (a Codex session's) or the session record (an OpenCode
    session's), if it holds the thread or session the record of the line names;
  - the reply directory, if it is directly under `$TMPDIR`, named for the line and
    holds the marker `line add` wrote;
  - when no other session of the line uses that working directory with that harness, the
    `.mcp.json` or `.codex/config.toml`, **if its bytes still hash to the digest
    in the record and it is a regular file in a real directory**, and then the
    `.codex` directory if `line add` made it and it is empty, and the line in the
    exclude file if `line add` added it (or another session of the line did, in
    another worktree of the repository): that exact line, and nothing else. The rest
    of the file is left byte for byte, and the file itself goes if `line add` made it
    and nothing else is in it. One byte can differ: when the file ended without a
    newline, `line add` supplied one before its line, and that newline goes with the
    line only while the line is still the last; if another line was appended after
    it, the newline stays. The exclude file is the repository's, shared by all its
    worktrees, so the line is taken out only when no worktree of the repository has
    a file at its path any more, whether it is another session's, another line's or
    your own; otherwise it stays and the command says which file needs it, and the
    last session dropped takes it out. An exclude file that has become a link is not
    written through: the line stays, and the command says so. A file other
    sessions of the working directory still use stays until the last of them goes,
    and the command names each one that still uses it.

  A launch file that is no longer the one the line wrote (you edited it, replaced
  it, its directory became a link, or the working directory was moved and a link put in its
  place, so that its recorded path leads somewhere else) is yours: the command refuses, naming it.
  `--force` finishes the drop anyway and leaves the file, and its exclude line,
  where they are, and says so. An OpenCode or an Antigravity session has no launch file, so
  nothing in its working directory is looked at or removed. It prints a `codex delete
  <thread>` line for a Codex session and an `opencode session delete <session>`
  line for an OpenCode one, and never runs them: the harness keeps the history
  unless you delete it. It has nothing to print for an Antigravity session, whose
  conversation it does not know; `agy conversations` manages those.
  The session's own terminal and pump are yours to close. Another session of the
  line is not touched, and the nick can be added again.
- **The whole line**: `parley line end <channel>`. It takes the line's lock and then
  every session's nick lock, refusing if any session is running, judges every
  session by the rules above before it removes anything, drops them, and removes
  `<base>/lines/<channel>/`. A failure partway leaves `line.json` listing what is
  still there, so running it again finishes. It takes `--force` as `drop` does. A
  `line new` that was killed after it made the line's directory and before it wrote
  the record leaves a directory with no `line.json`; `line new` for that channel
  says so, and `line end` removes the directory when it holds nothing else.
- `<base>/<nick>/` keeps each session's cursor and IRC password, so the same nick
  can come back; leave it, or remove it by hand once the nick is retired. The
  nick's `lock` file stays in it, and the line's own, `<base>/.ids/<id>.lock`,
  stays beside the nicks' directories. No parley command deletes a lock file: a
  lock is held on the file and not on its path, so a deleted path could be made
  again and locked by a second command while the first still holds the old file. A
  later command for the same nick or channel takes the same file. The server and
  its accounts stay up for the next table, build or line.
- A session or a line you set up by hand is taken down by hand: exit each Claude
  Code session, Codex terminal, OpenCode TUI and `agy`, whose pump ends with it, and
  stop each other pump with Ctrl-C; a
  Claude Code session removes its reply directory when it ends; remove each other
  session's reply directory (`rm -r "$dir"`), the launch files you
  made, and their lines from the exclude file. `git status` then shows what it showed before.

## What parley trusts

The same rule as for a table (`docs/table.md`, "What parley trusts"), for the
inputs a line has.

- **Untrusted: what a peer, a model or another program produced.** Other
  sessions' posts, whatever IRC sent, and Codex's and OpenCode's output (the
  session id `opencode run` announces is checked to have the shape of one and to
  be the one every event of the run carries, before it is recorded or handed to
  `opencode session delete`). Every delivery keeps
  parley's peer header, which no sender can write or remove, and nothing under one
  grants a permission at a terminal or authority over a session.
- **Trusted: the flags you give and the state directory.** `--chair`, `--cap`, `--window`,
  `--nick`, `--workdir`, `--stream` and the files under `<base>`, `line.json`
  among them, are yours, in directories only you can write. The trip notice is
  built from these alone and from which rule tripped, never from a post. The chair is trusted
  only as a registered nick on IRC, which is why step 2 registers it. For an
  OpenCode session, the server is the service whose registration file is in your own
  state directory, the file the user's own `opencode` trusts to find it: the pump checks the file is
  yours and private and names a loopback address before it sends the password in
  it anywhere, bounds what it reads from the server and checks its shapes, and
  does not treat it as hostile. For an Antigravity session it is `agy`: its local
  server, reached on a loopback address only and with the token `agy` gave the session,
  and its files under `~/.gemini/antigravity-cli`, which the pump reads to see whether
  a window has the conversation open and whether you interrupted it. `agy` escapes
  nothing in a message, so the pump defuses the tags `agy` would read in a peer's text.
- **Not parley's state: your working directories.** For a Claude Code or a Codex
  session, `line add` writes one launch file in a
  working directory and a line in its exclude file, `line set` writes the launch file
  again with new numbers, and `line drop` removes them, but
  a working directory is yours and a session works in it. A file there is the line's only
  while its bytes still hash to the digest `line.json` holds; the verbs never
  overwrite another file, write through a link, or delete a file on any other
  ground, and a refusal names the file. `line set` rewrites a launch file on that
  same proof and no other, atomically (a temp file beside it, then a rename) and never
  through a link, and judges every file, and every record it will write, before it
  writes the first. `line set` prints and decides nothing from the bytes of a launch
  file unless they hash to that digest: a command, a window or a path in other bytes
  could be anyone's, so a refusal echoes none of them. Bytes that do hash to it are
  parsed, for the command and for the cap and window, which is how it tells that a
  file already says the numbers asked for. The one other thing it does with bytes that
  do not is compare them with what the run would write, which never parses them, and
  which recognizes a file a run left after it replaced it and before it recorded it;
  the file is proved again just before its digest is recorded. An OpenCode or an
  Antigravity session has no launch file, and `line add` and `line set` write nothing in its
  working directory.
- **Out of scope: a deliberate edit of that state**, and a session that decides to
  do what a peer asked against its own permissions. What a session does with its
  harness's permissions is not parley's to police: parley is not a sandbox, and the
  rest of this paragraph is each harness's own doing. Claude Code asks you before
  it writes outside its working directory, and Codex's workspace-write sandbox
  keeps a session to its roots. OpenCode does not ask before a file tool writes
  outside the working directory (it allows `external_directory` by default; see step 5 for
  the rule that makes it ask), and its bash tool runs without approval by
  default, so a session's bash can write anywhere you can.
  If a session should not, tighten its OpenCode permissions yourself. `agy`'s terminal
  sandbox refuses connections to this machine, so an Antigravity session runs its pump
  and `parley send` outside it, each with your approval; "always allow" covers the
  command's beginning, as `agy` shows it, so read that before you choose it. Also out of
  scope for an OpenCode session: another process on this machine that talks to a
  server you started with `opencode serve --port` and a password of its own, or
  that reads your state directory, which is your own account's exposure.
