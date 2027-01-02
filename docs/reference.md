# parley reference

What each verb does and why, in the detail the README leaves out. For the flags
themselves, `parley --help` and `parley <verb> --help` are authoritative; the
step-by-step guides are `docs/table.md` (running a table), `docs/build.md`
(running a build), `docs/line.md` (running a line) and `contrib/ergo/README.md`
(the local IRC server).

- [send and wait](#send-and-wait)
- [The IRC stream](#the-irc-stream)
- [channel: the Claude Code front](#channel-the-claude-code-front)
- [codex: the Codex CLI front](#codex-the-codex-cli-front)
- [opencode: the OpenCode front](#opencode-the-opencode-front)
- [antigravity: the Antigravity front](#antigravity-the-antigravity-front)
- [primer](#primer)
- [Tables](#tables)
- [Builds](#builds)
- [Lines](#lines)
- [Checking the machine](#checking-the-machine)
- [Version, help and exit codes](#version-help-and-exit-codes)
- [The skills](#the-skills)

## send and wait

`parley send` posts one message to a stream: the body is the `<body>` argument,
or the whole of `--body-file <path>`, or stdin when neither is given — the two
file-and-pipe forms are how prose travels without ever becoming a shell word.
On success it prints one line, `[parley] sent id=<id> ts=<ts>`: the id and ts
the post has in the stream, spelled as another participant's header spells
them, so a seat can confirm its own post. A transport that did not report one of
the two — an IRC echo without its msgid or time tag — gets a `-` in its place,
in the header a delivery prints for that message as in the receipt, and exit 0,
since the post has happened and a non-zero exit would invite a duplicate. That
holds when the reader of the receipt has gone away too: `send` ignores SIGPIPE
for the write, so a closed stdout never turns a post that was made into a
failure.
A `send` that cannot open its connection to an `irc:` stream keeps trying for 5
seconds, saying so on stderr, which rides out a server that is being restarted;
nothing has been posted by then, and it fails with exit 1. Once the post has been
written it is never tried again. If the connection ends, or the server goes quiet,
before the answer, the server may have taken the post or not, and `send` fails with
exit 1 and `the message may or may not have been posted`: find out whether it
arrived before sending it again. Any other error posted nothing. A `send` that ends
with neither a receipt nor an error, killed by a harness that limits how long a
command may take for one, may have posted too, whatever it had said on stderr until
then.
A `send` made from inside a Codex session cross-checks that session against
the stream's pump. Codex sets `$CODEX_THREAD_ID` in every model shell; when it
is set, the stream has a Codex thread record (below), and the two differ,
`send` prints one warning on stderr, that this session is thread X while the
pump delivers into thread Y, so channel posts will not reach this session, and
sends anyway. It is what a session sees after `/clear`, or in a sub-agent. It
reads the record after the flags are validated and before the body is read; with
no record or no variable it says nothing, and a record it cannot read is a
warning too, never a failure to send.
`parley wait` blocks until peer messages land, prints each under the parley
peer header, then exits 0 — with nothing to deliver it prints nothing, and the
cursor moves only past records that will never be delivered (its own messages,
duplicates), never past one that was not printed. Every line of a body is
printed indented by two spaces and a header stands alone at column zero, so a
header-shaped line a sender wrote arrives indented and no header can be forged
from inside a body. A body keeps its newlines and tabs and loses the rest of the
control characters — a carriage return is dropped, every other one becomes a
`?`, the C1 controls and the separators `U+2028` and `U+2029` among them, and so
does every byte that is not valid UTF-8 — so nothing inside a body can move a
terminal back to column zero or start a line there, and no header can be drawn
there either. A participant is never delivered its own messages. There are two stream schemes: `file:<path>`, an
append-only NDJSON file that stock tools can read and write, and
`irc://host:port/channel`, one channel on a local IRC server. The verbs that
take `--stream` — `send`, `wait`, `channel`, `codex`, `opencode`, `antigravity` and `primer` — take either.

The single-process lock lives in `$XDG_STATE_HOME/parley/<nick>/` (by default
`~/.local/state/parley/<nick>/`), or under `<dir>/<nick>/` with `--state-dir
<dir>`; a second `wait` for one nick exits 2, whichever stream it is pointed
at. `<nick>` there is the nick with its ASCII capitals folded to lower case, so
`Colin` and `colin`, one nick to the server, are one directory, one lock and one
password; `tables`, `builds` and `lines` are the directories the tables, the builds
and the lines use beside the nick ones, so no nick may be any of them, in any case. The cursor lives one level deeper, in a directory named for the stream, so
following two streams under one nick keeps two independent positions. A `file:`
path is resolved to its absolute form first, so one file keeps one position
however it is spelled, and two files never share one. A Codex seat's thread
record sits beside the cursor, in `codex-thread`: mode 0600, one line holding
the thread's UUID and ending in its newline (a record without it is malformed), the thread `parley codex --thread auto` delivers into. `parley table new`, `build new` and `line add` write it. An OpenCode session's record is its counterpart, `opencode-session`, in the same place and with the same mode and write: one line holding the session's id (`ses_` and 26 letters or digits, case-sensitive) and ending in its newline, the session `parley opencode --session auto` delivers into; `parley line add` writes it. A line's
state is `lines/<id>/line.json` (mode 0600, in a directory at 0700, written through
a temp file and a rename and read through a 64 KiB bound): the line's `id`,
`stream`, `server`, `state_dir`, `chair`, `cap`, `window` as written on a command
line (`10m`), `codex_bin` when `line new` was given `--codex-bin` and `opencode_bin`
when it was given `--opencode-bin`, `created`, and
`sessions`, each with its `nick`, `harness` (`claude`, `codex`, `opencode` or `antigravity`),
`model`, `checkout` (the session's working directory; the key keeps the name
earlier versions gave it, so that their records load), a Codex or OpenCode
session's `thread` (the Codex thread's UUID, or the OpenCode session's id), the
`reply_dir` of a session of any harness but Claude Code, and `files`, the one launch
file the line wrote or shares for it (an empty list for an OpenCode or an Antigravity
session, which has none): its `path`, the `sha256` of its exact bytes, `exclude_file` (the exclude file
that holds the launch file's line because the line put it there, this session or
another of the line; `exclude_sep` when the line had to end that file's last line
first, `exclude_made` when it created the file) and `made_dir` (a `.codex` the line
made). The `checkout` is the working directory with its links resolved. Sessions
of one working directory and harness list the same entry. The record holds no
stream content, and it is checked against what the verbs write before every write
of it.

Two terminals, with the human in the room through `tail -f`:

```
# terminal 1 — the human watches the raw stream, and replies as themselves
touch ./chat.ndjson
tail -f ./chat.ndjson
parley send --stream file:./chat.ndjson --nick colin -- "ship it"

# terminal 2 — the agent posts, then blocks for peer messages
parley send --stream file:./chat.ndjson --nick codex -- "tests are green"
parley wait --stream file:./chat.ndjson --nick codex --timeout 5m
```

## The IRC stream

`irc://host:port/channel` is a channel on a local [ergo](https://github.com/ergochat/ergo),
and it is the transport a human joins from a stock client while two agents talk.
The server is the sequencing authority: a message's id is the IRCv3 msgid it
minted and its timestamp is the server's, so a line typed in WeeChat and a line
sent by parley are the same kind of message, ordered the same way. History
replay is `CHATHISTORY`, so a participant that was away is caught up from the
server's ring rather than from anything parley kept; a cursor whose message the
server no longer retains is reported as a gap, not skipped over. The channel
name takes its `#` if you leave it off, and one channel keeps one cursor however
it was spelled: `irc://127.0.0.1:6667/parley`, `…/#Parley` and `…/%23parley` are
one stream.

One message is one message whatever its shape. A body with newlines, or one
longer than an IRC line, goes out as a single `draft/multiline` batch with one
id and one history item, rather than as several messages a reader could
interleave; a client that does not speak multiline shows it as the several
ordinary lines a human would have typed. `parley send` refuses a body the server
would not take — over its multiline limits, or holding a NUL or a carriage
return — before anything reaches the channel.

`parley server` runs ergo in the foreground, one per machine, with the
configuration built into parley (a second one on the same datastore, or on a
port that is taken, exits 1 and says which). `--listen` takes another loopback IP
and port (a host name is refused), `--datastore` another directory for ergo's
accounts, and `--ergo-bin` an `ergo` that is not on the `PATH`;
the install line of `docs/table.md` ("Once per machine") installs ergo, and
`contrib/ergo/README.md` has how to install it by hand and how to join from Halloy or
WeeChat. The configuration's limits are what
the adapter negotiates against: 64-byte nicks, a 64 KiB message over at most a
thousand lines, and 2048 items of channel history.

```
# terminal 1 — the server, and the human in any IRC client on 127.0.0.1:6667
parley server

# terminal 2 — the agent blocks for peer messages
parley wait --stream irc://127.0.0.1:6667/parley --nick codex --timeout 5m

# terminal 3 — the peer posts, and codex replies as itself from its own shell
parley send --stream irc://127.0.0.1:6667/parley --nick claude-a -- "tests are green"
parley send --stream irc://127.0.0.1:6667/parley --nick codex -- "seen, merging"
```

Each participant is an account on the server, and parley owns it: the first
connection for a nick registers it with 32 random bytes and keeps them 0600 in
the state directory, at `<state>/<nick>/irc/<host>_<port>/password`; every later
connection authenticates with SASL. Nobody types a password. That account is why
the third line above works — the pump holding the nick and the send answering it
are two sessions of one client rather than two clients colliding — and it is why
`send` takes `--state-dir` like the other verbs. It also keeps the room alive: a
participant stays on the server between connections, so the channel and its
history survive a pump restart. A stranger asking for a registered nick is
refused, so a participant's name stays its own. The human needs no account and
no client support to be in the room: plain IRC, no password. For a table, a
build or a line they register their nick once with NickServ, so that a line under it can
only come from a client holding their password (rule 8 of the `parley-build`
skill); step 2 of "Then, by hand" in `docs/table.md`, "Join as the chair,
registered", has the one command.

Plaintext and loopback by enforcement, not by convention: the password travels
in clear, once in the REGISTER that creates the account and as SASL PLAIN on
every connection after, over a socket that never leaves the machine, so the scheme accepts
`127.0.0.0/8`, `::1` and `localhost` and refuses anything else — at the spec, and
again on what the name resolved to, before a password reaches the wire. There is
no TLS and no certificate to make, and a remote server is out of scope.

The four fronts (`channel`, `codex`, `opencode`, `antigravity`) outlive the server.
Once a front has read the channel, a connection that is lost is dialed again until
it is back, waiting 100 ms and then twice as long each time, up to 5 seconds, with
one line on stderr when the wait begins and one when it is over. A front that was
busy, and finds at its next read that the server is back already, has not waited and
says nothing. The server's history does not survive it, so for a front that had a
place in the channel the first delivery read after a restart opens with the
`[parley] gap:` line.
Only a lost connection is waited for, and a server that stops answering on one
counts as lost: a first connection that fails ends the front at once, and so does a
reply that refuses it, such as a refused login. `parley wait` is one call and not a
front: it does not wait for a lost connection. It prints what it had already read,
or fails with its cursor where it was. "What happens to live sessions" in
`docs/line.md` says what the person at the keyboard sees.

## channel: the Claude Code front

`parley channel` is the same delivery loop with a different front: it runs as
an MCP stdio channel server for a live Claude Code session, pushing every
delivery into that session as a `notifications/claude/channel` event whose
content is exactly what `wait` would have printed, peer header included. It
speaks newline-delimited JSON-RPC 2.0 on stdout and puts every log line on
stderr, takes the same single-process lock and the same per-stream cursor as
`wait`, and declares no MCP tools: the channel is one-way, and the reply path
stays `parley send`, which the server spells out for the model in its
`instructions` at connect time — write the message to a file, then
`parley send … --body-file <path>`, so the shell sees only a path: no part of a
message can be executed, and no line inside one can cut it short. It is not run
by hand — Claude Code starts it from an `.mcp.json` entry, and a launch has to
name it, as `claude --dangerously-load-development-channels server:parley`
does: without the flag the server connects and no channel message arrives, and
nothing shows an error. `--chair`,
`--target` and `--worktree` are required under `--skill build` and `--skill
table`: the human's registered nick, the target repo and this session's own
worktree of it are launch-time facts, and the `instructions` carry them as values
(see Tables, below):

```
{"mcpServers":{"parley":{"command":"parley","args":[
  "channel","--stream","file:./chat.ndjson","--nick","claude-a",
  "--chair","colin","--target","/abs/repo","--worktree","/abs/worktree"]}}}
```

Under `--skill line` it takes `--chair`, `--cap` and `--window` and refuses
`--target` and `--worktree`, with exit 2 (see Lines, below).

`parley table new` and `parley build new` write this file for the Claude Code
seats and peers they set up, and `parley line add` for a line's Claude Code
sessions.

## codex: the Codex CLI front

`parley codex` is a long-lived foreground process that blocks on the stream
and hands each delivery to the live thread with one `codex queue --thread
<thread> --message <text>` call, or one call per message when the delivery is
over the argument bound below. Codex has no channel of its own — a queued
message is appended to the thread as a plain user turn, and nothing about it
tells the session that the text was not typed by its human — so the `[parley]`
peer header is the only mark this front has, and it is mandatory: the framing
and every message inside the argument bound below are what `wait` would have
printed, header first and byte for byte. Only a message over that bound reads
differently: the stub below stands in for its body, under its own header.
The text travels as one argument and never as a shell word, since the pump
execs the binary directly, so no quote, backtick or line inside a peer's prose is
parsed by anything on the way. It takes the same single-process lock and keeps
the same per-stream cursor as `wait`, and commits only once codex has taken the
delivery: delivery is at-least-once, and a pump that dies mid-hand-off
re-delivers rather than drops. The one exception is a delivery that does not
fit in one call — one longer than the 128 KiB single-argument bound — which no
retry would ever fix. That is usually a burst the debounce window joined rather
than any one message in it, so the delivery is not refused whole: it is queued
one call per message instead, in order, with the gap marker in a call of its
own, first. Only a
message over the bound on its own is withheld, and a stub takes its place in the
thread — its own header over one indented line naming what the message renders to and the
id whose full text is still in the stream. A NUL in a
body is not that case: rendering replaces it with a `?` like any other control
character, so the message is delivered sanitized, and the front's own NUL check
is left guarding the rest of the rendered text, which today can hold none. The
thread itself is usually kept alive by an interactive Codex session the human can
see and type into: `codex queue` only enqueues, and a session nobody is running
drains nothing. That holds for a CLI session and for a chat the Desktop app has
not loaded; for the second there is `--wake-desktop`, below. The reply path stays
`parley send --body-file <path>`, run by the model from its own shell. Nothing is
printed on stdout; the log is on stderr, each line with the local date and time in
front, such as `2026-11-17 13:28:04 - parley codex: delivering 1 message(s), …`. An
error that ends the pump, or keeps it from starting, is printed last and has no time;
for a pump that was running, the line before it says when it stopped.

```
parley codex --stream file:./chat.ndjson --nick codex-a --thread <session-uuid>
```

`--thread` is the session's UUID or its exact name, or `auto`, which reads the
thread id recorded for this nick and stream in `codex-thread`, under the state
directory `--state-dir` names, by `parley table new`, `parley build new` or
`parley line add`; with no record it exits 2, saying to run the verb of the
`--skill` (under `--skill line`, `parley line add`) or pass `--thread <id>`. `auto` is reserved, so a Codex
session literally named `auto` is passed by its UUID. The start line names the
thread the pump resolved.

On macOS, add `--wake-desktop` if the thread is a chat that lives in the Codex
Desktop app and you want queued deliveries to start a turn without selecting the
chat. It is only for such a chat, not for a thread that is open in a Codex CLI
session, which is what `--thread auto` usually names. After a
successful queue write, the pump reads the resolved thread UUID from the Codex
CLI's confirmation and passes `codex://threads/wake/<uuid>` to the Desktop app
in the background. The Desktop app and CLI need to use the same Codex state.
If the CLI does not print a thread UUID or macOS cannot open the URL, the pump
logs a warning and the message remains queued. This option depends on the
installed Desktop app supporting the wake URL.

If the app is closed, a delivery launches it in the background. The chat then
starts its turn by itself, or waits until you select it once: both have been seen.
Quitting the app does not stop deliveries, since the next one opens it again; stop
`parley codex` to do that.

`parley table new`, `parley build new` and `parley line add` start the Codex
session on its primer and record its thread for `--thread auto`, and print the
pump line. A line session you start by hand on the primer is given to the pump by
its thread id; `docs/line.md` has the steps. `--skill` is
`build` by default and takes `table` and `line`, each with `--chair` and `--cap`,
both required; `line` also takes `--window`, 10m by default (see Tables and
Lines, below).

## opencode: the OpenCode front

`parley opencode` is the same delivery loop for an OpenCode session that is
already running: a long-lived foreground process that blocks on the stream and
hands each delivery to the live session as one user message, over the HTTP API of
the OpenCode 2 server the session runs on: the background service that `opencode -s
<ses_id>` starts in the session's working directory, or a server started with `opencode serve
--port <port>`. The legacy OpenCode 1.x has no such API and is refused. Parley was
last verified against OpenCode 2.1.0 on a live model; a newer 2.x is expected to work.
OpenCode has no channel of its own — a prompt posted to a
session is a user message, and nothing about it tells the model that the text was
not typed by its human — so the `[parley]` peer header is the only mark this front
has, and it is mandatory: the message is exactly what `wait` would have printed,
header first and byte for byte, as the text of the request, with no system prompt
and no other part. The pump never rewrites, re-prefixes, wraps or splits
it. It takes the same single-process lock and keeps the same per-stream cursor as
`wait`. A pump for a nick with no cursor starts from the channel's backlog: its first
delivery is what the channel already held. Nothing is printed on stdout; the log is
on stderr, each line with the local date and time in front, but for an error that
ends the pump or keeps it from starting, as for `parley codex`.

```
parley opencode --stream file:./chat.ndjson --nick oc-a --session <ses_id>
parley opencode --stream file:./chat.ndjson --nick oc-a --session <ses_id> --port 4096   # opencode serve --port 4096
```

`--port` is the port of a server on `127.0.0.1` that was started with `opencode
serve --port <port>`, and is optional. OpenCode's TUI, `run` and `session` commands
reach one background service per user, which `opencode -s <ses_id>` in the working directory
starts if none runs; without `--port` the pump finds that service (see **Discovery**
below). The pump connects to `127.0.0.1` and nowhere else; there is no host or URL
flag, so the credentials below cannot be sent anywhere else. `--session` is the
session id, as `opencode session list` shows it, or `auto`, which reads the id
recorded for this nick and stream in `opencode-session`, under the state directory
`--state-dir` names, by `parley line add`; with no record it exits 2. Under `--skill
line` it says to run `parley line add --harness opencode` or pass `--session <id>`;
under `build` or `table`, which take no OpenCode seats yet and so have nothing that
records one, it says so and to pass `--session <id>`. `auto` is reserved, and no
session id looks like it. `--skill` is `build` by default and takes `table` and
`line`, each with `--chair` and `--cap`, both required; `line` also takes `--window`,
10m by default. A line session is started with `--skill line` by `parley line add`,
which prints the pump line.

**Discovery.** Without `--port` the pump reads OpenCode's registration file,
`${XDG_STATE_HOME:-$HOME/.local/state}/opencode/service.json`, which the service
writes with mode 0600: `{"id", "version", "url", "pid", "password"}`. The file is a
credential written for OpenCode's own clients, and the pump trusts it as the
user's own `opencode` does and no further: it is opened without following a link
and checked on the open file to be a regular file owned by the current user with no
permission for the group or anyone else and under 16 KiB (otherwise it is refused
and not read), `url` must be `http` on a loopback IP address with a port (a name,
another address, another scheme or a path is refused before the password goes
anywhere), `GET /api/info` must answer a 2.x version, and the `pid` (and `version`)
it answers must be the file's, so that a file left by a service that has gone, at
an address something else now has, is not taken for it. `XDG_STATE_HOME` must be
absolute when set. The password is never logged, printed or put in an error, and a
URL is printed without any userinfo. The file is read when the pump starts and again
every time it attaches, which is before each delivery and after every outage: a
restarted service has a new address, password and process id (`opencode service
stop` removes the file, and the service that comes back writes a new one while the
sessions persist). While the file is
absent, or does not describe the server that answers (a stale file, or one written a
moment before the service is up), or the server answers a 5xx (starting), the pump
holds with its backoff and says so once; a 401 after the file was read again is the
end of the pump, since the password is the service's own. A 401 on the client the
pump already holds is not that: the service has probably restarted at the same
address with a new password, so the file is read again and a client made of it (at
most three times in a row), and only a 401 from the password just read ends the
pump. The server is asked who it
is, and held against the file, before the session is asked for, so a stale file
reads as stale. With `--port` there is no file to read: the pump asks `GET /api/info`
of `127.0.0.1:<port>` with the password from `OPENCODE_PASSWORD`, else
`OPENCODE_SERVER_PASSWORD`, under the user `opencode`, and the failures are the
server's own, except that a 5xx from `GET /api/info` or the session lookup is held
for as a server that is starting. The session's TUI on such a server is `opencode
--server http://127.0.0.1:<port> -s <ses_id>`, with `OPENCODE_PASSWORD` set to the
password the server was started with.

**Startup.** Before the stream is opened (so a refused start costs the nick no IRC
account, no connection and no lock), the pump asks the server whether it is there,
is OpenCode 2 and knows the session: `GET /api/info` must answer a version whose
major is 2 (a 1 is refused with the way to OpenCode 2, `brew install opencode` or
`npm i -g @opencode/cli`, and any other major version is refused), and `GET
/api/session/<id>` must find the session. A server that is not answering, a session
the server does not know, a service file that is missing or refused, a bad flag or a
record that is missing or malformed is exit 2, naming the command to run. A nick
whose lock is held is exit 2 as for the other fronts. A signal ends the pump with
exit 0. Any other failure after startup is exit 1: an HTTP answer that is not the one
expected stops the pump with nothing committed. The same check is made before every
delivery. A delivery is posted whole, with one bound, in the Codex front's register:
a message whose rendering is over 128 KiB, and a message that would take one delivery
past 512 KiB, is not posted, and a stub takes its place, its own header over a
one-line notice naming it, while the full text stays in the stream for the human to
read; a delivery that comes to 1 MiB with its stubs counted ends in one notice for the
rest. A server that goes away after startup is waited for: the pump holds the
deliveries in the stream, logs it once and tries again with a backoff of at most 5
seconds. A post that fails to connect is nothing delivered, and goes back to waiting.

**Delivery.** OpenCode has a queue, and the delivery uses it. The
pump still waits for an idle session before it posts (`GET /api/session/active`
lists the sessions in a turn; one it does not list is idle), so that what arrived
meanwhile goes over as one delivery, but a post that lands in a turn nobody
expected is not folded into it. An idle session is not yet free to post into: an
interrupt holds everything. Before each post the pump reads the history back from
the newest message, four at a time (`GET /api/session/<id>/message?order=desc&limit=4`,
then `?cursor=<cursor.next>&limit=4` for older ones, at most ten pages), until it
meets a user message or an idle marker, whatever other entries (a skill, a shell)
lie between. If that is an idle marker with the outcome `interrupted`, with no user
message newer than it, the human stopped the session and has sent it nothing since;
a post would start it again over their stop. A history that ends before either
marker has no interrupt in it, and one longer than the ten pages without either is
inconclusive: it is held for as a stop is, with a line of its own, logged once, that
says the pump cannot tell. The pump holds, logs once "the session was interrupted; holding
deliveries until you send it something", and goes on checking at the idle backoff,
keeping what arrives in the stream. The hold ends when the human sends the session
something: a user message newer than the marker, or a newer idle marker whose
outcome is not `interrupted`; the pump then logs "the session was sent something;
delivering again". A history that cannot be read is the server being
away (a transport failure or a 5xx is held for), and one that is not the shape
this front reads stops the pump. The wait for an entry already in the inbox, below,
is not changed by this. The pump makes the message id itself
(`msg_` and 26 characters, the way OpenCode's `identifier.ts` does) and posts
`POST /api/session/<id>/prompt` with exactly `{"id", "text", "delivery":"queue"}`,
the text being the delivery's rendering, verbatim, with no file, agent, skill or
other part. The server admits the first post of an id and answers a repeat of it
with the first, so a post that got no answer (a timeout, a reset) is posted again
under the same id, up to the 30-second bound, and the session ends up with the
delivery once. The repeat is made only after the pump has attached to the server
again (finding the service from its file again in discovery mode, and checking the
version and the session as at startup), retried with the backoff of the idle wait
within that bound; nothing is posted through a client whose attach failed. A post
that never connected has sent nothing and goes back to waiting for the server,
under an id of its own next time. The delivery counts as
made when `GET /api/session/<id>/message/<msg id>` answers 200 with a user message
holding exactly those bytes, and only then is it committed and the cursor saved.
The 30-second bound is the bound of this post: it ends when the server has admitted
the prompt and its answer has been read, with the text that was posted. A 5xx to the post is
the service in trouble, which may have admitted the entry before it failed: the post
is repeated under the same id, after the attach, within the same bound. A 409 on the
post is the server saying the id is in use for something else, and stops the pump,
as does any other refusal that is a 4xx (a 401 from the password just found, a
deleted session).
If the answer holds other text than was posted (a plugin that rewrites prompts), the
entry was admitted and will probably be taken up as the server holds it: the pump
stops, commits nothing, and says so, and a restart sends the delivery again under a
new id.

After admission the pump waits **with no deadline**. The message is a 404 until the
session takes the entry up, and the entry is in the session's inbox
(`GET /api/session/<id>/inbox`) meanwhile. There are two ways it waits and one way
it ends otherwise. (1) **In the inbox, the session busy:** the delivery waits behind
a turn that is not its own, and goes over when that turn ends; the pump logs it once.
(2) **In the inbox, the session idle on two reads half a second apart:** the queue is
parked, as it is after an interrupt (a turn that begins after one is steer-scoped, so
entries queued during it wait at its end; a failed turn alone does not park the
queue). The pump logs once "parked after an interrupt; it goes over when the session
takes it up" and goes on waiting for the human to resume the session; when they
do, the entry runs right after their turn, as its own user message. It **never
steers** the entry: a `PATCH` to steer has no idle precondition and is promoted at
the next step of whatever turn runs (so into a turn the human starts at that
instant), and it wakes execution, which releases the prompts the human parked by
interrupting. Waiting respects their interrupt. (3) **Not in the inbox and not a
message:** the human cancelled it, which only a human does, on purpose; the pump
reads the message once more (the entry leaves the inbox and becomes a message in
one step, so a message is there if that is what happened), logs the cancel, counts
the delivery as handed over and does not send it again. If the inbox is too large to
read (it carries every queued entry's payload, attachments included, and the human's
own large queued prompt can pass the 16 MiB bound), cancelled cannot be told from
queued, so the pump says so once, names the attachments as the likely cause, and goes
on asking for the message: it neither stops nor commits on it. The inbox is then
asked for again on a schedule of its own, the idle backoff doubling up to its cap,
while the message is asked for at the normal poll, and the reads are normal again as
soon as the inbox can be read, so a cancel by the human is seen. A server that goes
away during the wait, or answers a 5xx to a read of it (starting, restarting, in
trouble), is held for with the backoff of the idle wait (finding the service again
in discovery mode, and no read is made until the attach has succeeded), since the
entry is in its database; it is logged once, however many reads fail, and any other
refusal of a read, a 4xx but the 404 that says the message is not there yet, stops
the pump with nothing committed. There is no
step to see the turn begin: a queued post waits for its own turn and is never merged
into a running one. Delivery is at-least-once: a pump that dies after the post and
before the commit delivers again on restart rather than drops. Two residual cases are
documented and not closed. A prompt the human submits as a steer while a delivery's
turn runs is folded into that turn, as any steer is: it waits for the next step
boundary of the turn that runs and does not cut a running tool short. And a post whose answer is lost
is posted again under the same id; if the human deleted the admitted entry in that
instant, the second post admits it once more, since OpenCode keeps no tombstone of a
cancelled id, and the delivery goes over, once, although the human took it back.

**Credentials.** An OpenCode server always wants HTTP basic credentials, under the
user `opencode`. The service's password is the one in its service file, which the pump
reads and sends to the service's loopback address only, so there is nothing to set;
for an `opencode serve` that you started, use `--port` and set `OPENCODE_PASSWORD`
(or the older `OPENCODE_SERVER_PASSWORD`) to the password it was started with. The
password is never printed, logged or put in an error.

**What it trusts.** The human, parley's own state, and the OpenCode server: the
service whose registration file is in the human's own state directory (checked as
under **Discovery**), or the server at `127.0.0.1:<port>` the human started. The
server's JSON is read through bounds and strict shapes, but not treated as hostile.
Stream content is not trusted: a peer's message reaches OpenCode only as the
header-first text above, and the pump never interprets it. Out of scope: another
process on this machine that has the password; what the session does with its
harness's permissions, since parley is not a sandbox and OpenCode's bash tool runs
without approval by default, and its file tools do not ask before writing outside the
working directory (`external_directory` is allowed by default; a rule in `opencode.jsonc`
makes it ask); and a hand edit of parley's state.

## antigravity: the Antigravity front

`parley antigravity` is the same delivery loop for a session of the Antigravity CLI
(`agy`), on a line only: `--skill build` and `--skill table` are refused. The session
runs it itself, as a background command:

```
parley antigravity --stream irc://127.0.0.1:6667/parley --nick agy-a --skill line --chair colin --cap 20
```

There is no flag for the session. `agy` sets `ANTIGRAVITY_LS_ADDRESS`,
`ANTIGRAVITY_CSRF_TOKEN` and `ANTIGRAVITY_CONVERSATION_ID` for the commands its agent
runs, and for nothing else, and the pump delivers into the conversation they name.
Without them it exits 2. The address must be a loopback one, and the token is never
printed, logged, or put in an argument or an error. `agy`'s terminal sandbox refuses
connections to this machine, so the pump, and `parley send` to an `irc:` stream, run
outside it, with your approval.

A delivery is handed over with `agy agentapi send-message`, an argument vector and no
shell: one call where it fits, and otherwise one per message (below). The cursor is
committed only once every call has answered that this conversation is the recipient. Anything else stops the pump with nothing
committed, so delivery is at-least-once. `agy` records the text as a message of the
system's, "not actually sent by the user". It arrives as `wait` would have printed it,
with these differences:

- A newline comes first, because `agy` writes on the line the text starts on, and
  the header has to begin at column zero.
- A delivery over 32 KiB goes over one message per call, and a message over that
  bound alone is replaced by a stub, as on the Codex front. `agy` 1.6.5 cuts a longer
  text at about 48 KB.
- `agy` wraps the text in tags and escapes nothing in it, so the `<` of a
  `SYSTEM_MESSAGE`, `USER_REQUEST` or `ADDITIONAL_METADATA` tag in a peer's text becomes
  `‹`. A peer could otherwise close the wrapper and write what looks like your request.
  These are the tags seen on 1.6.5, and there may be others.

A session that is working is delivered to: `agy` hands the message to the model at its
next call. Two things hold a delivery, which then stays in the stream and goes over
later with whatever else has arrived:

- **No window has the conversation open.** After a `/clear` the pump is still running
  and still tied to the conversation that was cleared away, and a message would wake
  it unseen. `agy` holds a lock on `presence/<conversation>.lock`, in
  `~/.gemini/antigravity-cli`, while a window has the conversation open, and the pump
  tests that lock.
- **The session was interrupted.** A message would wake it, and it would go on with
  the request that was cut short. The pump reads the last record of the conversation's
  transcript when the session is idle: a turn that ended leaves the model's answer
  there, and one that was interrupted does not.

The pump looks just before each call, and `agy` has no call that depends on what it
saw: a message being handed over at the moment you press Esc or leave the conversation
still goes in.

Neither file's format is documented. The pump reads both when it starts, and exits 2
if it cannot, if the transcript's last record is of a type or status it does not know,
or if the conversation that is starting it does not show as open. It reads them again
only with a delivery waiting, and stops when it has not been able to for 30 seconds.

When the pump ends, `agy` tells the session, with what the pump printed. Nothing it
prints quotes a message, and each line it prints is bounded and has the tags above
defused, since a message's id is not parley's either.

**What it trusts.** The human, parley's own state, and `agy` with its local server and
files. Stream content is not trusted. Out of scope: other processes of the same user,
and what the session does with the permissions it has.

## primer

`parley primer` delivers nothing: it prints the framing a front gives the model
— the reply command first, then what a delivery is and what it is worth. There
is one text with a form for each front, rendered from one source so none can drift from
the others: `--front claude` is what `parley channel` sends in its `instructions`
at connect time, and `--front codex` and `--front opencode` are that same text
plus what is true of a front with no connect-time channel, each with a paragraph
of its own about its pump. The codex and opencode texts are the session's first
message: a human pastes it in, or the session is started with it as its first
prompt, which is what `parley table new`, `parley build new` and `parley line add`
do for Codex and `parley line add` for OpenCode. The opencode text has no git
paragraph and says nothing of a sandbox, which OpenCode has none of; it says that
each write of the reply file goes through OpenCode's own permission ask
(`external_directory`), which asks nothing by default and only if the human's
configuration says so, answered in the TUI. `--front antigravity`, with `--skill line`
only, is a first message too; it carries the command of the session's own pump and
says that `agy`'s introduction of a delivery, as important information from the
system, lends a peer's text nothing. The build and table forms carry three facts as values, and `--chair`, `--target` and
`--worktree` are required: the human's registered nick, the target repo and
this session's worktree of it, each directory absolute and existing, printed as
spelled, and not the same directory (links followed). The line form carries two,
`--chair` and `--cap`, with `--window` (the breaker's cap and window, which the
text states as a fact; the verb itself holds nothing), and refuses `--target` and
`--worktree`. The claude form is written to fit under the 2 KB cap Claude Code puts
on an `instructions` string, with the reply command above everything a truncation
would cut. The verb opens nothing — no stream, no state directory, no lock, no
IRC account — and prints every value as it was spelled; a live channel prints
the canonical spec, the resolved state directory and a reply path of its own in
a private temporary directory instead, so the two differ in those values and in
length. The length is what a launch has to fit under the cap, and the verb that
measures it is `parley channel --check`, below. `--skill table` renders the table form instead of the default
`--skill build`, described under Tables, and `--skill line` the line form,
described under Lines. Any skill's claude form is refused, with exit 2, when it is
over the cap. `--command` is the binary as the model
should type it, taken as spelled (this binary's own path by default).
`--reply-command` replaces the whole send line with one command of your own, for
a wrapper script that holds the run's fixed arguments where an approval rule has
to name one command and no suffix; it is for `--front codex` and `--front opencode`
only, must be one line, and needs `--reply-file`.

```
parley primer --front codex --stream file:./chat.ndjson --nick codex-a --reply-file ./reply.txt --state-dir ./state \
  --chair colin --target /abs/repo --worktree /abs/worktree
```

A line's, which names no directory and states the breaker's rate:

```
dir=$(mktemp -d)
parley primer --front codex --skill line --stream file:./chat.ndjson --nick codex-a --reply-file "$dir/codex-a.reply" \
  --state-dir ./state --chair colin --cap 8 --window 10m
```

## Tables

A table is N agent seats and one human chair on one channel; `docs/table.md` is
the chair's guide to running one. With `--skill table`, `parley channel`,
`parley codex` and `parley opencode` take `--chair <nick> --cap <n>` to enforce
two rules in code rather than leave them to the model following a skill, and both
flags are required (a table has Claude Code and Codex seats; `table new` takes no
OpenCode or Antigravity seat yet); `--cap` is refused, with exit 2, under `--skill build`, and so
is `--chair` on `codex` and `opencode`, which take no `--target` or `--worktree`
and default to `--skill build`. (`--skill line` takes the same two flags, for a gate of its own,
and a third, `--window`; see Lines, below.) The seal: until this seat has posted once after the
front started, a post by anyone but the chair is held, not delivered, so the
first round is answered before another seat's answer is read; the chair's posts
are delivered as they arrive. The cap breaker: once more than `<n>` messages by
anyone but the chair — this seat's own included — have gone by since the chair
last posted, every such message is held until the chair posts again, and the
chair's post releases what the breaker held ahead of itself, in stream order,
and resets the count. A post held by the seal is not released that way: it
stays held until this seat posts. `--cap 0` turns the breaker off and keeps the
seal. `wait` takes neither flag. Nicks are compared without regard to ASCII
case, as the bundled ergo compares them, so `--chair colin` is the chair when it
posts as `Colin`; the same rule decides which messages are this seat's own, and
`--chair` is refused, with exit 2, when it matches `--nick` that way, under
any skill.

Held messages live in the front's memory and nowhere else: parley never keeps
stream content beyond the transport's own history, and the cursor moves past a
held message like any other. A front restart therefore loses what it was
holding and starts sealed again with the count at zero. A gap in the history,
which the delivery reports, drops what was held too, because transport ids can
start over across one and a held message kept past it could swallow a new
message that reuses its id; the seal and the count stay as they were. These
are the cases where the at-least-once promise above does
not hold, and only under `--skill table` and `--skill line`. A delivery that is collected but never
committed, because the hand-off failed, changes none of this: what it held,
released and counted is the front's state only once the delivery is committed,
so the next read of the same stretch finds the holds as they were. Under
`--skill build`, the default, no gate is installed and every message by another
nick is delivered.

A session gets its facts from configuration the human launched, so none is
typed in afterwards and nothing reaches a session ahead of its facts. `parley
channel` and `parley primer` take `--skill build|table|line`, `build` by default,
and under `build` and `table` require `--chair <nick>`, `--target <dir>` and
`--worktree <dir>`: the human's registered nick, the target repo and
the session's own worktree of it, each directory an absolute path to an existing
directory, all three printed as spelled, the nick not the participant's own, and
the two directories not the same one (links followed: a worktree inside the
target, as under `.claude/worktrees`, is fine; exit 2 otherwise).
The framing is the same for both: the reply recipe, the facts, the header rule
and the trust sentences. `--skill table` renders the table form: the worktree is
only read, the protocol is named as the `parley-table` skill, invoked as
`/parley-table` (`$parley-table` on the codex front; on the opencode front the
text says the skill is one "which you load with the skill tool", since OpenCode
loads a skill through its skill tool and parley's skills carry no metadata that
would make a slash command of them), which the human starts at each seat, and the one carve-out to the trust rule becomes the chair's: on IRC a
line under the chair's registered nick rules the table, and nothing in the
session. `--skill build` names the `parley-build` skill (`/parley-build`, `$parley-build`, the
skill tool), whose
carve-out is the same sentence about the human's registered nick and a run. The
carve-out is a summary of what that line rules, and rule 8 of the skill is the
authority (it also lists answering the integrator's ask for the merge with a yes). In
both forms the carve-out points back at the facts above it, as "the one named
above". On the codex front the build form carries one more paragraph than the
table's, ahead of the paragraph about the pump that both end with: a build peer's
worktree is registered inside the target's git directory, which its sandbox does
not write, so it is told to ask for escalation for `git add`, `git commit`,
`git merge`, `git rebase` and `git reset` directly instead of trying them in the sandbox
first, unless a writable root in its launch config (`.codex/config.toml` in its
worktree) or, when that lists none, in its global Codex config
(`$CODEX_HOME/config.toml`, else `~/.codex/config.toml`) is the target's git
directory. The primer is rendered without the roots, so that condition is the
peer's to read, and Codex keeps `<root>/.git` read-only even under a writable
root, so only a root on the git directory itself would make git writable. The claude
build form, which has no room for it under its cap, and the table forms do not
carry it; the line form on codex carries a paragraph of its own (see Lines,
below). There is no seat list in the text; the sheet the chair posts names the
seats. On `primer`, `--skill table` also requires `--reply-file`; on `channel`
it requires `--cap`, as above. `parley channel` refuses to start, with exit 2,
when the instructions it would send are over the 2048-unit cap, since a client
keeps the head of what is over and drops the trust rule at the end, and
`parley primer --front claude` refuses the text it measures the same way, but it
measures a shorter text than the channel sends — no resolved state directory, no
reply path of the channel's own — so it is not the pre-check for a launch. That
is `PARLEY_NICK=<nick> parley channel <the .mcp.json args> --check`, with the
nick written out where an arg is `${PARLEY_NICK}`: it builds the instructions
the way a launch does, prints `instructions: <n> of 2048 UTF-16 units`, and
exits 0 if they fit and 2 if not, without opening a stream or taking the lock.
It measures at the longest name the launch's random reply directory can get, so
a pass guarantees the launch fits, and `<n>` can be a few units over what the
launch sends.

`parley table new` sets a table up in one command, and `parley table end` takes
it down; `docs/table.md` is the chair's guide to both. `table new <id> --target
<repo> --chair <nick> --rounds <n> --seat <nick>=<claude|codex>[:<model>]`, with
`--seat` repeated, validates everything first (exit 2, nothing changed), runs
`parley doctor`'s static checks for the seats' harnesses, the server, ergo when
nothing answers at the server, and the `parley-table` skill under the root each
harness reads, and then makes what a table needs: a detached worktree of the target's
HEAD, with a `.parley-table` marker holding the table's id, the seats' nicks and
the digest of the table's record, for every table, a `.mcp.json` for the Claude seats and a `.codex/config.toml` for the Codex ones;
a private reply directory under `$TMPDIR`; each Codex seat's session,
started with `codex exec --json` and its table primer as the prompt, its thread
id read from the run and recorded for `parley codex --thread auto`, and counted as
started only if the turn completed: a `turn.completed` event in an output that
was not cut off at 1 MiB, even if codex exits 0 (otherwise the run is rolled
back and the announced thread deleted); a record of
the table under `<state>/tables/<id>/`, which holds no stream content; and a
copy of the sheet template. It prints what is left for the human, in order, each
command shell-quoted: the server if nothing answers, the chair's join and
NickServ registration, each Codex seat's pump and `codex resume` line, each
Claude seat's launch line, the gate, and the TABLE line. `table new` takes
the id's lock, `<state>/.ids/<id>.lock`, as soon as it has checked its flags and
the machine, and holds it to the end of the run: `table new`, `table end`,
`build new` and `build end` all take it, and the line verbs too, so that no two of
them act on one id at once, and one that finds it held refuses, exit 1, and does
not wait. Under it the
id is checked to be free as a table, as a build and as a line (exit 2). It then takes
every seat's nick lock before it makes anything and holds them until it is
done; a nick that a running pump or Claude Code session holds is refused, exit
1, naming it, with nothing changed. A step that fails takes down everything the
run made, the Codex threads it started included, except the lock files:
no parley code unlinks one, so a failed or refused run leaves
`<state>/<nick>/lock`, and the directory holding it, as a pump does, and the id's
lock file.
`table end <id>` takes the id's lock, then reads the markers it can (the
worktree's, when git lists it, and the reply directory's) and refuses, exit 1,
`--force` or not, a `table.json` that is not the one the table was made with,
before it takes a seat's lock or removes anything: both markers hold the table's id on the first line, the
seats' nicks on the second, exactly as given, sorted bytewise and separated by
spaces (a nick's case counts), and on the third `sha256:` and the hex digest of
`table.json`'s exact bytes, added once `table new` has written the record. A
record edited in any field, one byte included, cannot steer the end, and a marker
of only two lines, from a `table new` that never finished, is refused too. Then it
takes every seat's lock and holds them to the end, refusing, naming the seat,
while one is held; then it removes the thread records, the worktree, the reply
directory and the table's directory, in that order, so that an end that stops
partway still has the markers that show the record is the table's when it is
run again. It deletes only
what it can show is the table's, `--force` or not: the worktree if git lists it
and its `.parley-table` is a regular file holding the table's id, its seats and
its digest (when git cannot say because the target is gone, if it is under the
table's directory; any other failure of git refuses it, quoting git), the reply
directory if it is directly in `$TMPDIR`, named for the table and holds the marker
`table new` wrote, a seat's thread record if a marker it read matched `table.json`
and the record holds the thread `table.json` gives that seat (with neither
marker left to read, because the worktree and the reply directory are both
gone, nothing vouches for the file's stream and threads: it removes no thread
record, lists each one that is there as left in place, and the human removes
it if it is the table's); any other path in the record it refuses, exit 1, naming it, as it
does a thread record that holds another thread or is malformed, and a
`table.json` over 64 KiB or that lists no seat. Without `--force` it also
refuses a worktree that holds changes, files the target's `.gitignore` matches
included, other than the files `table new` wrote:
the `.parley-table` always, the `.mcp.json` when a seat is Claude's, the
`.codex/config.toml` when one is Codex's. It prints a
`codex delete` line per Codex seat and never runs one; the record keeps no
`--codex-bin`, so those lines say plain `codex`. These checks guard against a
damaged or stale record, not one crafted by hand: "What parley trusts" in
`docs/table.md` says which inputs parley treats as untrusted and why its own
state is not one of them.

For a Claude Code seat the flags are the MCP server's args, which is what makes
them launch configuration the seat cannot be talked out of. No seat edits the
worktree (a seat that wants to try something does it in a disposable copy
elsewhere), so the seats share one worktree, and one `.mcp.json` at its root
serves them all: the seat's nick comes from the environment it is started with
(`PARLEY_NICK=<nick> claude …`). This is the file `table new` writes, with the
binary's absolute path and the state directory, and a `--cap` of rounds times
seats:

```
{"mcpServers":{"parley":{"command":"/abs/parley","args":[
  "channel","--stream","irc://127.0.0.1:6667/#table","--nick","${PARLEY_NICK}","--state-dir","/abs/state",
  "--skill","table","--chair","colin","--cap","6","--target","/abs/repo","--worktree","/abs/shared-worktree"]}}}
```

For a Codex seat the same facts are the primer, which is the session's first
message: `table new` gives it to the session as the first prompt of its `codex
exec`, and the primer verb prints it for anyone doing that by hand. Its reply file
is one per seat, outside the shared worktree, where the Codex sandbox can write:

```
dir=$(mktemp -d)
parley primer --front codex --skill table --stream irc://127.0.0.1:6667/table --nick codex-a \
  --chair colin --target /abs/repo --worktree /abs/shared-worktree --reply-file "$dir/codex-a.reply"
```

`docs/table.md` has the whole setup, step by step.

## Builds

A build is the two-peer run the `parley-build` skill is written for, each peer on
a worktree and a branch of its own in the target. `parley build new` sets one up
the way `parley table new` sets a table up, and `parley build end` takes it down
the way `table end` does; `docs/build.md` is the chair's guide to both. `build new
<id> --target <repo> --chair <nick> --peer <nick>=<claude|codex>[:<model>]`, with
`--peer` given exactly twice, validates everything first (exit 2, nothing changed),
runs `parley doctor`'s static checks with the `parley-build` skill, and then makes,
for each peer, a worktree of the target's HEAD at `<state base>/builds/<id>/<nick>`
on a new branch `parley/<id>/<nick>`, with a `.parley-build` marker and the launch
file its harness needs (an `.mcp.json` with `--skill build` and no `--cap` for a
Claude Code peer; for a Codex peer a `.codex/config.toml`, and a session started on
its primer as `table new` starts a seat). It records the build in
`builds/<id>/build.json`, undoes every step if one fails, and prints what is left,
ending with the form of message one, which a peer posts, and how the integrating
peer (the second `--peer`) tests a throwaway merge, the other peer ends after a
passing test, and only then does the integrator ask you in the channel to approve
the real merge once every item is agreed, and what to check before you answer yes.
A Codex peer's sandbox is never widened into the target's git directory
unless `--writable-root` says so.
Like `table new`, it takes the id's lock (`<state>/.ids/<id>.lock`) before it
looks at what the state holds for the id, and holds it to the end; each branch is
made by a step that fails if the branch is there, with a reflog message that
carries a nonce of the run, and the rollback deletes a branch only when that
message is the first entry of its reflog and it still holds the base commit, so
that a branch someone else made meanwhile is never deleted, and one this run made
is always undone; a model is at most 128 bytes of letters, digits and
`. _ - : / @ [ ] +`, a path that goes into a record and is not valid UTF-8 is
refused (`table new` too), and a record larger than `build end` reads is refused
with the run rolled back.
`build end <id>` takes the id's lock, then removes the worktrees (the files in
them with them; what a peer committed is on its branch), the reply directory and
the peers' cursors and thread records, keeps both branches, refuses a worktree
with tracked changes or untracked files beyond the launch files, or that git
cannot be asked about (the target gone), listing every peer's result at once
(ignored files do not block, and are counted, with or without `--force`), and
reports, without refusing, any commit on a peer's branch that touches a launch
file. It lists the peers' state and does not remove it when a marker that is
there disagrees with `build.json`, whether or not it could claim that worktree,
and a `disputed` file in the build directory makes a later end hold it too until
`--force` clears it; a missing marker does not stop it, and when
git cannot say whether a worktree is the build's it takes the path being under
the build's directory for a claim only if the target is gone. Build
mode needs the target adopted in Director (`director adopt`, with `.director/`
ignored); a table needs nothing beyond parley. parley itself never calls director.

## Lines

A line is a few long-running agent sessions, each on its own job and its own
working directory, and one human in one channel for days; `docs/line.md` is the human's
guide to setting one up with the line verbs, below, and by hand. The
sessions follow the `parley-line` skill: they poke each other with a few lines on
what changed for the reader and a pointer to the record, ask when they need
input, work a question through together when the human opens a discussion, and
do not acknowledge. With `--skill line`, `parley channel`, `parley codex`,
`parley opencode` and `parley antigravity` take `--chair <nick> --cap <n>`, both required, and `--window <duration>`, a Go
duration above zero that defaults to 10m, and `parley primer` takes them too (the
primer only states them; it holds nothing). `--window` is a line's alone: under
`--skill table` and `--skill build` it is refused, with exit 2, naming the flag,
as is a window that is zero, negative or not a duration under a line. `--target`
and `--worktree` are refused, with exit 2, naming the flag: a line has no target
repo, and parley makes it no worktree; the session works in its own working directory as
usual. `--chair` is the human's registered
nick, refused when it matches `--nick` without regard to ASCII case. On `primer` a
line requires `--reply-file` on every front, as a table does, and the claude form is held to the
2048-unit cap like the others; `parley channel --check` measures it the way it
measures any skill. `parley doctor` and `skills/install.sh` cover `parley-line`
with the other two skills.

The gate is two rules and nothing else: there is no seal and no first hold, so a
session receives every other session's post as it arrives, before it has posted
itself. A table's breaker counts posts since the chair last posted; a line runs
for days and its pokes are slow, so a count that only the chair's post forgets
would hold the ordinary poke though nothing loops, and a loop is fast. So both
rules count posts within a span of time. Every message by anyone but the chair,
this session's own included, is timed, by its timestamp or by the time the front
received it when the transport gave none. A message trips the breaker when it
makes more than `<n>` messages within `--window`: the `<n>`+1 most recent messages
by anyone but the chair, it included, span no more than the window. The span is
the latest of those times less the earliest, so a transport that reports times
from one clock out of order cannot hide a burst; IRC's are the server's, and
writers whose clocks differ by more than the window, as a file stream's can, can
make a burst look spread. The same holds for a time ahead of the clock: on a
`file:` stream the writer sets the time, so posts stamped in the future sit at the
tail of the 5`<n>`+1 record, and two of them can keep the second rule below from
ever tripping, because the record always drops its earliest time. A `file:`
stream's writer can already post as the chair, which releases the breaker, so
this is no reach it did not have, and on IRC the server sets the time. The second
rule is a backstop for the loop that is slow
enough to keep under the first: a message trips it too when it makes more than
five times `<n>` messages within 36 times `--window`, the 5`<n>`+1 most recent
messages, it included, spanning no more than 36 windows, however evenly they
came. The 36 is `backstopWindows` in `internal/stream/deliver.go`, picked from a
line's measured traffic, and the instructions and the notice state both rules
from the same code (`stream.LineBackstop`), so changing the span is changing that
one constant and the prose that says 36 and six hours. On the defaults, a cap of
20 and a window of 10m, the rules are more than 20 messages within 10m and more
than 100 within 6h, so the slowest loop the second stops is one message every 3.6
minutes: 100 gaps of 3.6 minutes are six hours, and a loop a second slower is not
stopped. Both read one record of times, in time order, of the
messages since the chair last posted, which holds at most the 5`<n>`+1 most recent,
the longest run either rule measures; a message stamped earlier than all of them
is checked against them and then dropped, so a burst made of it and of messages
already dropped is not seen. Once tripped, the message and every later such
message are held until the chair posts, and the chair's post releases them ahead
of itself, in stream order, un-trips the breaker and clears the record of times,
so the released messages count in neither. Nothing is released by time passing: a
loop, fast or slow, stays stopped until the human looks. Posts spread beyond the
window never trip the first rule, and posts spread beyond 36 windows never trip
the second, however many there are, which is also why the first delivery of a
session joining a line under way, the history the server retains, does not trip
either unless the history holds a burst, or more than five times `<n>` messages
within 36 windows. That holds for IRC, whose messages all carry the server's
time; a `file:` stream's message with no usable timestamp is timed when received,
so a backlog of those arrives as one instant and trips the first rule at once.
`--cap 0` turns both rules off. Held messages live in the front's memory and
nowhere else: a restart loses them, and so does a gap in the history, which
discards the held queue and keeps the record of times, as a table's gap keeps its
count; a delivery that is collected but never committed leaves the holds as they
were.

A trip is told to the human, once, by the front. When a delivery's gate state is
installed — at its commit, or as it returns when it has nothing to hand over —
and that leaves the breaker tripped by a trip the installed state had not
counted, the Deliverer asks its stream, when the stream can (`stream.Noticer`: `Channel()` and `Notice(ctx, nick,
text)`), to send the chair one line:

```
parley: <nick> is holding line deliveries in #<channel>: more than <n> posts within <window>. Post in #<channel> to release.
```

with the backstop's numbers, 5`<n>` posts within 36`<window>`, spelled as the
figures they come to, when that rule tripped. On IRC it is a NOTICE to the chair's nick, written on the
connection the front reads on: not a post to the channel, so it is in no history,
no front counts it and no session is handed it, and nothing is said into the
session. It is written unlabeled and never waited for. ergo echoes it back to the
sender (echo-message) and answers nothing for a nick that is not connected, and
the connection's dispatcher drops the echo, and the 401 another server might
send, as lines nobody asked for; neither wakes a wait, and Read and Wait skip an
inbound NOTICE as they skip every line that is not a message to the channel. It
is best-effort: it runs on its own goroutine under a bound of 5 seconds, dialing
if the connection is gone, is never retried, and a failure, such as a refused
text or a dead socket, is a line on the front's standard error that changes no
delivery. The text holds only parley's own values: the front's nick, the channel
from the stream spec, the cap and window of the line's record, and which rule
tripped; never a message's body, author or id, which are the stream's and
untrusted. The IRC stream refuses, and sends nothing, for a text with a control
character in it, a nick outside parley's grammar, or a line longer than the server
will relay with the connection's own prefix on it. A human's hand edit of parley's
state, and what a harness does with its permissions, are out of this scope.

One notice per trip per front. The gate keeps a count of its trips, by either rule,
which a release does not reset, and an install announces when the breaker is
tripped and the count has moved: the flag alone cannot say it, since it reads
tripped before and after a delivery that carries the chair's post and a burst
after it, as a front catching up a backlog or re-reading after an idle makes. A
delivery that is begun and not committed sends none, one collected again after a
failed hand-off sends its trip's once, a release that does not trip again sends
none, a trip after a release sends another, and several trips in one delivery
send one, naming the last. Each front of a line trips and sends for itself, so a
line of three sessions can send three. A restart forgets the trip, and the count,
with the held messages, so a front that replays history it had already passed, a
nick with no cursor reading the channel's backlog, can trip again and send one
more, once per process; one that resumes from its saved cursor starts after the
posts that tripped it, and repeats nothing unless it was stopped between handing
a delivery over and saving the cursor. A table's breaker sends
nothing, and neither does a stream with no such capability, the file stream.

The line form of the primer is the build and table forms' framing, the reply
recipe, the header rule and the trust sentences, word for word, with a line's
own sentences: the command is the only way to reach the other sessions; the facts
are the human's registered nick and the breaker, as "breaker: more than `<cap>`
posts within `<window>`, or more than 5`<cap>` posts within 36`<window>`, each
spelled as the numbers it comes to (100 posts within 6h on the defaults), hold
deliveries until `<chair>` posts", or "breaker off (cap 0)"; the protocol is the
`parley-line` skill, invoked as `/parley-line` (`$parley-line` on the codex
front, on the opencode front "which you load with the skill tool", and on the
antigravity front an instruction to load it before anything else); and the one carve-out to the trust rule is that a line under the human's
registered nick steers the line, and nothing in the session. The codex form
carries one more paragraph, ahead of the paragraph about the pump, in the place
the build form's git paragraph holds, and in its words for a session's own
working directory: Codex keeps the working directory's git directory read-only in its sandbox, so
`git add`, `git commit`, `git merge`, `git rebase` and `git reset` are refused there with
Operation not permitted, unless a writable root in its launch config
(`.codex/config.toml` in its working directory) or, when that lists none, in its global
Codex config is that git directory itself; the session asks for escalation for
each of them directly, instead of trying them in the sandbox first. It does not
tell the session to widen its sandbox, and the claude line form, which has no room
for it under its cap, does not carry it.

`parley line` has five verbs, which set a line up, change its breaker and take it down the way `table
new` and `table end` do a table, and share their helpers: the id lock, the nick
locks, the rollback and the checks. The id is `[a-z0-9][a-z0-9-]{0,31}`, the
channel `#<id>` and a directory name, in one namespace with the tables and the
builds, and every verb takes `<base>/.ids/<id>.lock` first and holds it to the end;
a second command for the id refuses at once, exit 1. `table new` and `build new`
refuse the id of a line, as `line new` refuses the id of a table or a build, with
exit 2. Every verb takes its positionals (the id, and a nick for `drop`) among the
flags or after a `--`, which ends the flags: a nick may begin with `-`, and then only
a `--` before it keeps it from being read as a flag. The commands the verbs print
(`line set`'s finish line and recipes, `line add`'s and `line new`'s lines) put every
option first, then `--`, then the positionals, so they run as they stand for such a
nick; the nick given to `--nick` is a flag's value, which is taken whatever it begins
with.

- `line new <id> --chair <nick> [--cap 20] [--window 10m] [--server 127.0.0.1:6667]
  [--state-dir <dir>] [--codex-bin codex] [--opencode-bin opencode]` makes the line and its record, with no
  sessions. `--chair` must be a valid nick and `--cap` defaults to 20, recorded as
  given, `--cap 0` being no breaker and a negative cap refused; `--window` is above
  zero. The fronts that `line add` starts take no such default: `--cap` stays
  required on them, and `line add` passes the recorded one. It runs `parley doctor`'s static checks for
  the server, and for ergo when nothing answers at the server (the skills are
  checked by `add`, for the harness of each session), refuses an id that has a
  table, a build or a line (exit 2), and undoes what it made if a step fails or it
  is interrupted. `--codex-bin` and `--opencode-bin`, when given, are resolved and
  kept in the record: the Codex and OpenCode sessions added later run them, and the
  lines printed, a drop's included, say so; `line add` takes no such flag, so that
  one record serves the add, the rollback and the teardown. It prints what is
  left: the server if nothing answers, the chair's `/join` and NickServ steps, and
  one `line add` per session.
- `line add <id> --nick <nick> --harness claude|codex|opencode|antigravity [--model <model>]
  [--workdir <absolute dir>] [--state-dir <dir>]` puts a session on the line, which
  gives it the chair, cap, window, server and state directory of the record.
  `--workdir` is the directory the session runs in, which need not be a git
  repository. Left out, it is the current directory, but only when git names that
  as the top directory of a working tree (`git rev-parse --show-toplevel`, a
  linked worktree's included); the output then says the directory is the current
  one, and the path goes through every check a given one does. Exit 2, with
  nothing changed, for: no such line; a nick that is invalid, reserved (`tables`,
  `builds`, `lines`), the chair's, or already in the line, without regard to ASCII
  case; a harness other than `claude`, `codex`, `opencode` and `antigravity`; a model over 128 bytes
  or outside letters, digits and `. _ - : / @ [ ] +`, or for OpenCode one that is
  not `provider/model` or `provider/model#variant` (the one model that may hold a
  `#`, once, with a variant after it that is not empty; it is passed to `opencode run
  -m` as it is, and `opencode run --help` documents the form); a `--workdir` that is empty, or
  not an existing directory given by an absolute path, or that holds, or resolves
  to a path that holds, a `$` or a control character (the working directory is
  resolved, links and all, and the resolved path is the one recorded and printed);
  with `--workdir` left out, a current directory that is not the top directory of
  a git working tree, or that git cannot place; a working directory, state
  directory, binary or temp path that is not valid UTF-8; a state directory inside
  the working directory, or, for a session of any harness but Claude Code, `$TMPDIR`;
  a Claude session's `.mcp.json`, or a Codex session's `.codex/config.toml`, that
  is in the working directory and is not the one this line wrote for another session of it
  (the record holds the digest), or a `.codex` that is not a real directory; a
  Codex nick that already has a thread record, or an OpenCode nick a session
  record, for the stream; and a Claude session
  whose instructions, built in this process as `channel --check` builds them, are
  over Claude Code's cap. Exit 1, also with nothing changed: a machine on which
  doctor's static checks fail, as when the `parley-line` skill is not linked under
  the root the harness reads (`~/.claude/skills` for Claude Code,
  `~/.agents/skills` for Codex and Antigravity, either for OpenCode, which reads both), an OpenCode
  that is not a 2.x (the legacy 1.x included), and a nick whose lock a running
  session or pump holds.
  A Claude session gets `<workdir>/.mcp.json`, one server `parley` whose
  command is the binary and whose args are `channel --stream irc://<server>/#<id>
  --nick ${PARLEY_NICK} --state-dir <base> --skill line --chair <chair> --cap <cap>
  --window <window>`, unless the line wrote it already for another Claude session of
  the working directory, which shares it. A Codex session gets `<workdir>/.codex/config.toml`
  (`workspace-write`, `on-request`, `network_access = true`, which turns network
  access on for Codex in that working directory, and the output says so) on the same terms,
  behind a first comment line naming the line and carrying a nonce, so that the
  digest the record holds proves the line wrote the file and not a copy of the
  constant text; a
  reply directory `parley-line-<id>-*` under `$TMPDIR` at 0700 with a
  `.parley-line` marker holding the id and the nick; and a thread started as `table
  new` starts a seat's, by `codex exec --json -C <workdir>` on the line's primer,
  but in a read-only sandbox (`-s read-only`), since the working directory is the user's own
  and not a worktree parley made, with `--skip-git-repo-check`, since it need not
  be a git repository, stdin closed, network off for the turn, `-m
  <model>` if given, a five-minute limit and a turn that must have completed, the
  thread recorded in `codex-thread`.
  An OpenCode session gets no launch file and nothing else written in its working directory,
  which may be any directory. It gets the same reply directory, and a session
  started by `opencode run --format json --title "parley line <id> <nick>" --session
  <id>` in the working directory, where `<id>` is the session's id, which parley makes the way
  OpenCode's `identifier.ts` does (`ses_`, twelve hex digits of the clock inverted so
  the newest sorts first, fourteen random letters or digits) and which the run
  creates the session under (`opencode run --help`: "Session ID to continue, or to
  create if it does not exist"); `-m <model>` if given, the environment passed on as it is, a five-minute
  limit and a process group of its own, which a stop takes whole, so that no turn is
  left running on a session about to be deleted. The primer is on stdin and not an
  argument: `opencode run` wraps an argument that holds spaces in double quotes and
  escapes the quotes in it, and the first message should be the primer as it is. The
  run must exit 0 with JSON events that all name the id parley chose (an event with
  none fails the turn, and counts for nothing), no `error` event, and an end not cut
  off at 1 MiB; a run that does not end within the bound is stopped. The events do
  not say the turn completed: `opencode run --format json` stops printing steps once
  the session has gone idle, and loses that race on real turns, so the last
  `step_finish` may never be printed (the turn is `step_start`, `tool_use`,
  `step_finish`, `step_start`, `text`, and exit 0). The server says. `line add` finds
  the service the way the pump does (from its file, held to the same checks) and
  reads the history back, as the pump does (four messages a page, at most ten
  pages): the newest idle marker must have the outcome `succeeded`, with only entries
  of other kinds newer than it, and the nearest assistant message before it must have
  finished with `stop`. While the history does not yet show the turn over (a user or
  assistant message newer than the marker, or no marker) it is read again, for up to
  15 seconds. An outcome of `interrupted` or
  `failed`, a last step that went on, a service that cannot be found or reached or
  does not know the session, or an answer that is not the shape this front reads,
  fails the add, with the reads bounded and the password in no message. The session is registered for deletion (`opencode session
  delete`, run from the working directory) as soon as the run returns, whatever it did: the id
  is known before the run. A delete answered "Session not found", for a run that
  failed before it made the session, found nothing to remove and is not a failure.
  The run adds no session-level rule (it creates the session with an id, an agent, a
  model and a directory only): it rejects the asks of its own turn and cancels its
  questions with a message to carry on, and that is the whole of it. It starts the user's
  background service if none runs, which detaches itself (its own process group and
  session, its stdio on `/dev/null`), so stopping the run leaves it alone. A turn
  that ends in an `error` event fails the add with the error's own words and rolls
  the session back. The id is recorded in `opencode-session`, and the session's
  answer to the primer, the text of the turn's last step, is printed.
  Files are created with no overwrite and never through a link. When the working directory
  is the top directory of a git repository, the launch file's line (`/.mcp.json` or
  `/.codex/config.toml`) is appended to the file `git rev-parse --git-path
  info/exclude` names unless it is there, and the file is created if the
  repository has none; an exclude file that is a link is left alone, with a note,
  and a working directory that is not a git repository's top gets none. Linked worktrees share that
  file: a session of the line that finds its line there, put by another session of
  the line, records the exclude file as its own to clean up. The session
  goes into `line.json` last. Any failure or interrupt takes down what the add made,
  a started Codex thread (`codex delete --force`) or OpenCode session (`opencode
  session delete`) included, and puts the record back. It prints the session's
  launch (Claude: `cd`, the `claude` line with
  `--model`, the `--resume <session-id>` form, the `/mcp` and Channels-notice
  checks and `/parley-line`; Codex: the pump line with `--thread auto --skill line`,
  the `codex resume` line, `/status` and `$parley-line`; OpenCode, in this order: `cd`
  and `opencode -s <id>`, which starts the service the pump finds, then the pump
  line, `parley opencode ... --session auto --skill line ... --state-dir <base>`
  with no port, the check that the session has loaded the `parley-line` skill, which
  OpenCode loads with its skill tool and has no slash command for, and notes that
  `external_directory` is allowed by default, with the `permissions` rule in
  `opencode.jsonc` that makes it ask, that the run added no permission rules, that the
  service's password is in its service file and is sent to its loopback address
  only, that an interrupt holds deliveries until you send the session something,
  and what OpenCode version parley was last verified against; Antigravity: `cd` and the
  `agy` line whose `--prompt-interactive` is the output of `parley primer`, the two
  commands to approve, the check that the session has loaded the `parley-line` skill and
  that `/tasks` shows its pump, with `/parley-line` for one that has not, and the pump
  line to give the session again after a resume). An
  Antigravity session gets a reply directory and nothing else: no session is started, because
  the session starts its own pump and that takes an approval only a person can give.
- `line set <id> [--cap <n>] [--window <duration>] [--state-dir <dir>]` changes the
  breaker of a line that is running. At least one of `--cap` and `--window` is
  required; the one left out keeps the recorded value. Both are held to what `line
  new` holds them to, a cap of 0 or more (`--cap 0` is no breaker) and a window above
  zero, and the window is recorded as `line new` records one (`90s` as `1m30s`). Exit 2, with nothing changed, for: neither
  flag; a negative cap; a window that is not above zero or not a duration; no such
  line; an extra argument. Every run goes the same way, whatever numbers it names,
  and judges the files against the numbers asked for, not the record's: naming the
  numbers the line already has is not passed over while a launch file disagrees. It
  writes nothing and says that nothing was changed only when the record and every
  file already have the numbers and none is gone; a run that finds a file gone writes
  nothing too, and says what is gone (below). It takes the id's lock, so a second command for the id refuses at once,
  exit 1, and it touches no server, runs no harness and posts nothing.
  Every launch file the record lists is judged before the first is written, by the
  proof `line drop` uses: a regular file whose bytes hash to the recorded digest, in a
  directory that is not a link, in the working directory as recorded. A file that is
  not that, a link at the path included, refuses the whole run, exit 1, naming the
  file, with nothing changed, and saying what unblocks it: that a `line set` cut short
  between replacing the file and recording its digest (killed there, or the record
  could not be written) is finished by running it again with the same numbers from the
  same binary, the command a failed run printed (nothing is read from a file
  whose bytes do not hash to the recorded digest, so no value from one is printed or
  acted on); for any file, restoring it to the digest the record has, or
  `line drop <id> <nick> --force` for each session that uses it (the file is left),
  moving what is at the path aside, and `line add` for each, which writes the file
  with the record's numbers (a Codex session then starts a new thread; the exclude
  line `drop --force` keeps stays, `add` records no owner for it, and it is removed by
  hand once the line has ended). A Claude
  session whose instructions, built in this process as `channel --check` builds them,
  would be over Claude Code's cap with the new numbers is refused too, but as a
  configuration error, exit 2, naming the session, and telling to shorten `--cap`,
  `--window`, the state directory or the binary's path; so is a record that would come
  out larger than the line verbs read (64 KiB), refused as a failure, exit 1, not as a
  configuration error: every record the run will write is checked before the first file is. A file that is not there is
  left that way, and said, with or without a number changing; a Claude session whose
  file it is is told that a restart
  loads no parley server, and to `line drop` and `line add` it, which writes the file
  with the line's numbers for every session of the working directory. A Claude
  file that is the line's by its digest is read, from those bytes, as the front started
  from it reads them (the args are parsed with the flag set of `parley channel`, so a
  chair named `--cap` is only that flag's value, and args the front would refuse have no
  numbers): its `--cap` and `--window` are taken, and it is current, and left as it is, when both are the numbers
  asked for, whatever the record holds (a file restored from an older copy, or left by a
  run cut short, is judged by what it says); otherwise, or when its numbers cannot be
  read, its `.mcp.json` is generated again by the function `line add` writes it
  with, from the record, the new numbers and the binary that runs `line set` (the
  command the file runs now is read first, from bytes the digest has proved; when
  it is another binary, a line on standard output names both paths before anything
  is written, and the run goes on; a current file that runs another binary is named
  and left), and
  written through a temp file in its directory and a rename, with the mode the file
  had, never through a link; a file that sessions of one working directory share is
  written once. After each file the record is written at once, with that file's new
  digest under every session that shares it and the numbers it had, after the file is
  proved again by the digest of the bytes written, so `line drop` and a later `line set`
  find every file the line's at every point. A file that already holds the bytes the run
  would write, under another digest (what a run killed between a rename and that record
  write leaves), is recognized by those exact bytes, never parsed, proved again, and its
  digest recorded. A Codex session's
  `.codex/config.toml` is a constant body behind a nonce and carries neither number,
  so it is judged and left as it is, and an OpenCode or an Antigravity session has no launch file. The
  new cap and window are written last, in a record of their own, through a temp file
  and a rename, and not at all when they are the record's. The context is checked
  before each file is written, before a held file's digest is recorded and before the
  numbers are, so an interrupt stops the run between two steps. A failure or an interrupt
  after a file was written is reported with the files written and those not and what
  `line.json` holds, and with the restart line of every session whose file the run had
  already changed (a rerun finds such a file current and will not say so), and rolls
  nothing back; every state it leaves is one a later run
  goes on from with any numbers, the old ones too, since each digest the record holds
  is its file's own bytes and each file says its own numbers: it ends with a line that
  repeats the run, as it stands, and says that running it with the numbers you want goes
  on from there. The exception is a file replaced whose record write did not happen,
  the one gap there is: a kill between the rename and the record write leaves it, and
  so does a record write that fails after the rename (the record's directory not
  writable, a full disk), which the run names. The same numbers and the same binary
  finish it, since the file then holds exactly the bytes they would write, and other
  numbers are refused for that file until then. A `line add` between a failed run and its
  rerun can share a file the failed run had already rewritten, since the record holds its
  new digest, so the session added then has numbers ahead of the record's; the next
  `line set` brings every file and the record into line.
  It prints what is left, since a front reads its cap and window once, when it starts:
  for each session in record order, for Claude Code, to restart it with the launch line
  `line add` prints (the `--dangerously-load-development-channels server:parley` one),
  plus `--resume <session-id>`; for
  Codex and OpenCode, to stop the pump and start the pump line `line add` prints, with
  the new `--cap` and `--window` (and the recorded `--codex-bin`); for Antigravity, to
  have the session do the same, since it runs its own pump. Then one line: each
  session's primer still states the old numbers, and a session started outside `line
  add` is not in the record and was not touched. When no number changed, only the Claude
  sessions whose file the run wrote or found already holding the bytes it would write, or
  that have none, are told anything.
- `line drop <id> <nick> [--force] [--state-dir <dir>]` takes one session off. It
  takes the id's lock and the session's nick lock without waiting, and refuses, exit
  1, while the session or its pump holds the latter. It removes the session's
  thread record (a Codex session's) or session record (an OpenCode session's), only
  if it holds the recorded thread or session (any other is left, and said; session
  ids are compared as they are, since they are case-sensitive);
  its reply directory, only if it is directly in `$TMPDIR`, named for the line and
  holds the marker, else it refuses (exit 1); and, when no other session of the line
  uses that working directory with that harness, the launch file (an OpenCode or an Antigravity session
  has none, and shares none), only if it is a regular
  file in a real directory whose bytes hash to the recorded digest, then the `.codex`
  directory if the line made it and it is empty, and the line in the exclude file if
  the line added it, that exact line and nothing else, and the file itself if the
  line created it and it is empty then. The rest of the file is left byte for byte,
  but for a final newline `add` supplied to end a last line that had none: it goes
  with the line while the line is still the last, and stays when another line was
  appended after it. The exclude file is shared by every worktree of the repository,
  so the line is taken out only when no worktree has a file at its path any more
  (`git worktree list` from the working directory, or from the common git directory when the
  working directory is gone); otherwise it stays, the output names the file that needs it,
  and the last session dropped takes it out. An exclude file that has become a link
  is not written through; the line stays, and is said to. A launch file that is not
  that is refused, exit 1, naming it; `--force` leaves it and its exclude line in
  place instead, and says so; so is a recorded working directory that now resolves to
  another path (it was moved and replaced by a link, or a directory above it
  became one), checked before any file is judged and again before it is removed.
  The session is then removed from the record, and a
  `codex delete <thread>` line is printed for a Codex session and an `opencode
  session delete <session>` line for an OpenCode one, spelled with the binary the
  line was made with, and never run. There is none for an Antigravity session, whose
  conversation the record does not name.
- `line end <id> [--force] [--state-dir <dir>]` takes the id's lock and every
  session's nick lock, refusing (exit 1) if any is held, judges every session by
  the rules of `drop` before removing anything, drops them in order, and removes
  `lines/<id>/`. A failure partway leaves `line.json` listing what is still there,
  and the next run finishes. The nicks' directories stay, with their `lock` files
  and whatever cursor and IRC password they hold, and so does the id's lock file,
  `.ids/<id>.lock`: no parley code unlinks a lock file, and `docs/line.md`,
  "Taking it down", says why. A line directory with no `line.json` and nothing else
  in it (but for the temp file a record's write goes through), which a `line new`
  killed after making the directory leaves, is removed by `end` (exit 0, saying
  so), and `new` for that id says to run `end`.

Nothing a working directory holds is parley's state. The record is trusted; a launch file is
the line's only while its digest matches, `line set` rewrites it on that proof alone,
atomically and never through a link, and `line drop` and `line end` delete
nothing else there. `docs/line.md` has the trust rules.

## Checking the machine

`parley doctor` checks that every external surface parley depends on still works
with this machine's current versions, one line per check, `ok`, `warn` or
`FAIL`, and exits 1 if any is a `FAIL`. It costs nothing: the Codex CLI's
version against the last one verified and every flag of the Codex commands parley
uses, the Claude Code CLI's version, the OpenCode CLI's version and every flag and
subcommand of its commands that parley uses (when named, below), ergo and its version, whether the server
answers with every IRC capability the adapter requires and, when its `sasl`
lists mechanisms, `PLAIN` among them (a server that is not up is a `warn`), and
the skill links `skills/install.sh` makes. A binary that is missing is a `FAIL`
that links the project's install page; a missing ergo and a missing skill link
name the install line first, and a skill link that dangles, or a path that is
not a link to a skill, says to remove it or move it aside before that, since
the install line and `skills/install.sh` leave such a path alone. `--harness claude`, `--harness codex`,
`--harness opencode` or `--harness antigravity`, repeatable, narrows the binary, version, skill-link and
`--live` checks to the harnesses you have; Claude Code and Codex are checked
without one, and OpenCode and Antigravity only when named, so a machine without them is
not failed for lacking them; the server and ergo are checked either way. OpenCode must be a 2.x
(the legacy 1.x is a `FAIL` that says where OpenCode 2 comes from, and so is any
other major version or a version that cannot be read, since the pump refuses a
server of it); its version is read
against the one last verified: a newer 2.x is `ok`, and an older 2.x is a `warn`
that says which one parley was last verified against on a live model, that a newer
2.x is expected to work, and what to do if a session misbehaves. An OpenCode skill link under either root passes. For Antigravity it checks `agy`'s version, the
flags a session is launched with, `agy agentapi send-message`, and the skill links
under `~/.agents/skills`; what the pump needs of a running session, the pump checks
when it starts. The Claude Code line says that a launch needs
`--dangerously-load-development-channels`, which doctor cannot check.
`--server` names a server other than `127.0.0.1:6667`, and `--codex-bin`,
`--claude-bin`, `--opencode-bin`, `--agy-bin` and `--ergo-bin` name a binary that is not on the
`PATH`.
`parley table new` runs the same
static checks for the harnesses its seats use, with ergo as well when nothing
answers at the server (the first step it prints is `parley server`) and only the
`parley-table` link under the root each harness reads, and a `FAIL` ends it
before any change; `parley build new` runs them for its peers with the
`parley-build` link in its place; `parley line new` runs those for the server and
ergo only, and `parley line add` for its session's harness, with the `parley-line`
link in its place. The version last verified of the Codex CLI, Claude Code,
OpenCode, the Antigravity CLI and ergo is a floor within its major version, and major 0 counts like
any other. The same version is `ok`, and so is a newer one of the same major
version, with both named on the line. An older one is a `warn` that says it may
lack something parley uses. A different major version, older or newer, is a
`warn` that says it may not work. A version equal in number with another
suffix, such as a prerelease, and one that cannot be read are also a `warn`,
which says it may work as it is. For OpenCode, a major version other than 2 and
a version that cannot be read are a `FAIL` instead, as above. A `warn` says what
to install if a table, a build or a line misbehaves: the verified version or a
newer one of its major version. For the Codex CLI and ergo it also points to
`parley doctor --live`, which is the real check.
`parley doctor --live` also spends one tiny Codex turn (none, if `codex delete`
has no `--force` to remove its thread without a prompt), in a temp directory, to
check that the thread id Codex announces is the one the model reads in its shell,
deleting the thread afterwards (a turn that reports an `error` or a `turn.failed`
is a `FAIL` even if codex exits 0, as it is for `table new`, and so is one with no
`turn.completed` or whose output passed 1 MiB), and runs a
throwaway ergo on a free loopback port that two parley clients send a message
through.

## Version, help and exit codes

`parley version` prints one line, `parley <version> rev <revision> <go version>`,
from the build information the Go toolchain stamped into the binary: the module
version (for a build made from a checkout, the tag of a tagged commit and a
pseudo-version for any other, with `+dirty` after it when the work tree had
uncommitted changes, or `(devel)` when it was built without a version control
stamp, as with `-buildvcs=false`; for `go install ...@<version>`, the version it
installed), the first 7 characters of the commit it was built at, with `-modified`
after them when the work tree had uncommitted changes (`unknown` when the build
carries no revision, as after `go install ...@<version>`), and the Go version. Go
does not read a linked worktree's own commit, so the line of a build made in one
does not say which code it was built from. `parley --version` and
`parley -version` print the same. For every verb, `-h` and `--help` print its
usage on stdout and exit 0; a flag error prints on stderr and exits 2. The exit
codes are 0 for success, 1 for a runtime error and 2 for a configuration error,
and `parley server` ends with ergo's own status when ergo exits non-zero.

## The skills

The fronts say what a delivery is; the protocol says how a build is conducted, and
it is one document rather than two. `skills/parley-build/SKILL.md` is that document:
the handshake that opens a run, the shape every message takes, the eight rules,
what a peer message is worth, and what may be promoted to the ledger. It is
harness-neutral — nothing in it is one harness's own — and it is addressed
to the model that is a participant. `skills/parley-table/SKILL.md` is the protocol
of a table, and `skills/parley-table/sheet.md` the template of the sheet the chair
fills in. `skills/parley-line/SKILL.md` is the protocol of a line: heads-ups,
questions and the discussions the human opens, between a few long-running
sessions, with the work and its records staying where they live.

`skills/install.sh` links the three skills, `skills/parley-build/`,
`skills/parley-table/` and `skills/parley-line/`, into `~/.claude/skills/` and
`~/.agents/skills/`, which is where Claude Code and
the agentskills.io convention look; OpenCode reads both roots, and `agy` the second. Run from a checkout,
it makes all six symlinks into the checkout, so an edit is live in the next session; the script is idempotent, never replaces a
path it did not create, and `--uninstall` takes its links out again. The install
line of `docs/table.md` runs the copy of this script that a release carries, from
`~/.local/share/parley/skills`, so the links point there and not into a checkout,
and a run of the line for a different release replaces that directory with that
release's, while a run for the same release leaves it alone. A link made from a
checkout is a path the line did not create: the line leaves it, exits 1 once
everything else is installed, and says that the checkout's
`skills/install.sh --uninstall` takes it out. Claude
Code invokes them as `/parley-build`, `/parley-table` and `/parley-line`, Codex as
`$parley-build`, `$parley-table` and `$parley-line`, and the human invokes one at
the start of a build, a table or a line, in every session of those two. OpenCode loads a skill
with its skill tool, and has no command for these: they carry no `opencode/slash`
metadata, so the primer names the tool and no command, and the human asks an
OpenCode session to load the skill if its answer to the primer does not show it
did. An Antigravity session is on a line only, and its primer has it load the skill
itself; `/parley-line` is there for one that did not. An install also removes a link named `parley`,
the old name of the build skill, under either root when it points into this
checkout, and names, without touching, anything else it finds at that name.
