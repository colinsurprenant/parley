package antigravity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// The variables agy sets for a command its agent runs, and for nothing else.
const (
	AddressEnv      = "ANTIGRAVITY_LS_ADDRESS"
	TokenEnv        = "ANTIGRAVITY_CSRF_TOKEN"
	ConversationEnv = "ANTIGRAVITY_CONVERSATION_ID"
)

// DefaultBin is the Antigravity CLI's own name.
const DefaultBin = "agy"

const (
	// requestTimeout bounds one read of the run state, and sendTimeout one
	// agentapi call, which took under a tenth of a second when measured.
	requestTimeout = 5 * time.Second
	sendTimeout    = 30 * time.Second
	// waitDelay is how long a finished call's pipes may stay open.
	waitDelay = 2 * time.Second
	// maxAnswer bounds what is read of an answer. agentapi answers with the text
	// it was given, whose JSON is at most six times maxCallBytes.
	maxAnswer = 1 << 20
	// maxRecord bounds how much of the transcript's end is read for its last
	// record; agy shortens the long fields of the records it writes there.
	maxRecord = 1 << 20
	// maxReason bounds what an error quotes of a name agy wrote: a run state, or a
	// transcript record's type or status.
	maxReason = 300
)

// RunState is what a conversation is doing, as agy's server spells it.
type RunState string

const (
	Idle       RunState = "RUN_STATE_IDLE"
	Running    RunState = "RUN_STATE_RUNNING"
	Cancelling RunState = "RUN_STATE_CANCELLING"
)

// ErrRefused is agy's server refusing the token, which no later try can mend.
var ErrRefused = errors.New("agy's server refused the token this pump was started with")

// ErrNotFromSession is a pump that was not started by an agy session's agent.
var ErrNotFromSession = errors.New("this must be started by the agy session itself: agy tells only the commands its agent runs where its server is; ask the session to run this as a background command, outside the terminal sandbox (a command you type with ! does not get it either)")

// conversationID is the form of agy's conversation ids. It is checked because the
// id becomes part of a file's name.
var conversationID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// Live is a Session of the agy that started this process.
type Live struct {
	conversation string
	address      string
	token        string
	bin          string
	presence     string
	transcript   string
	http         *http.Client
}

// FromEnv returns the session whose agent started this process, from the
// environment agy gave it. home is the user's home directory, where agy keeps its
// data, and bin the agy to call. No error quotes the token.
func FromEnv(getenv func(string) string, home, bin string) (*Live, error) {
	address, token, id := getenv(AddressEnv), getenv(TokenEnv), getenv(ConversationEnv)
	if address == "" || token == "" || id == "" {
		return nil, ErrNotFromSession
	}
	if err := checkAddress(address); err != nil {
		return nil, fmt.Errorf("%s %q: %w", AddressEnv, address, err)
	}
	if strings.IndexFunc(token, func(r rune) bool { return r > unicode.MaxASCII || !unicode.IsGraphic(r) }) >= 0 {
		return nil, fmt.Errorf("%s holds a character no token has", TokenEnv)
	}
	if !conversationID.MatchString(id) {
		return nil, fmt.Errorf("%s %q is not a conversation id", ConversationEnv, id)
	}
	data := filepath.Join(home, ".gemini", "antigravity-cli")
	dialer := &net.Dialer{Timeout: requestTimeout, Control: loopbackOnly}
	return &Live{
		conversation: id,
		address:      address,
		token:        token,
		bin:          bin,
		presence:     filepath.Join(data, "presence", id+".lock"),
		transcript:   filepath.Join(data, "brain", id, ".system_generated", "logs", "transcript.jsonl"),
		http: &http.Client{
			Timeout: requestTimeout,
			// No proxy and no redirect: the token goes to this machine only.
			Transport:     &http.Transport{DialContext: dialer.DialContext},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Conversation is the id of the conversation this session delivers into.
func (l *Live) Conversation() string { return l.conversation }

// checkAddress refuses an address that is not on this machine.
func checkAddress(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return errors.New("want host:port")
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return errors.New("the port is not one")
	}
	if ip, err := netip.ParseAddr(host); host != "localhost" && (err != nil || !ip.IsLoopback()) {
		return errors.New("it is not on this machine, and the pump connects nowhere else")
	}
	return nil
}

// loopbackOnly refuses a connection to what "localhost" resolved to if that is
// not a loopback address.
func loopbackOnly(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || !ap.Addr().IsLoopback() {
		return fmt.Errorf("%s is not a loopback address", address)
	}
	return nil
}

// RunState asks agy's ConversationService what the conversation is doing.
func (l *Live) RunState(ctx context.Context) (RunState, error) {
	body, err := json.Marshal(map[string]string{"conversationId": l.conversation})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+l.address+"/product.v1.ConversationService/GetConversation", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("X-Antigravity-Csrf-Token", l.token)
	resp, err := l.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", ErrRefused
	default:
		return "", fmt.Errorf("agy's server answered %s", resp.Status)
	}
	var answer struct {
		ID    string `json:"id"`
		State struct {
			RunState RunState `json:"runState"`
		} `json:"state"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAnswer)).Decode(&answer); err != nil {
		return "", errors.New("agy's server gave an answer that is not the JSON expected")
	}
	if answer.ID != l.conversation {
		return "", errors.New("agy's server answered for another conversation")
	}
	switch answer.State.RunState {
	case Idle, Running, Cancelling:
		return answer.State.RunState, nil
	}
	return "", fmt.Errorf("agy's server named a run state parley does not know, %q", reason(string(answer.State.RunState)))
}

// OnScreen reports whether an agy window has the conversation open. agy holds a
// lock on the conversation's presence file for as long as one does: verified on
// agy 1.6.5 with the conversation on screen, cleared away, resumed, and attached
// to and detached from the shared server. The format is not documented, which is
// why Check refuses to start on a conversation that does not show as open. The
// lock asked for is a shared one, given back at once.
func (l *Live) OnScreen() (bool, error) {
	f, _, err := openRegular(l.presence)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	} else if err != nil {
		return false, fmt.Errorf("look at the lock of %s: %w", l.presence, err)
	}
	return false, syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

// knownTypes and knownStatuses are all that 116 transcripts of agy 1.6.4 to 1.6.6
// held.
var (
	knownTypes    = map[string]bool{"USER_INPUT": true, "SYSTEM_MESSAGE": true, "PLANNER_RESPONSE": true, "GENERIC": true, "CHECKPOINT": true}
	knownStatuses = map[string]bool{"DONE": true, "RUNNING": true, "CANCELED": true, "ERROR": true}
)

// openRegular opens a file of agy's to read, and returns its size. A link is not
// followed, and nothing but a regular file is taken.
func openRegular(path string) (*os.File, int64, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, 0, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a regular file", path)
	}
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, fi.Size(), nil
}

// TurnEnded reads the last record of the conversation's transcript. A turn that
// ran to its end leaves the model's answer there, one that calls no tool, or the
// record of a compaction. A turn interrupted while the model wrote left the request
// it was answering on agy 1.6.5, and the answer, marked CANCELED, on 1.6.6; one
// interrupted in a tool left that tool's record, marked so, or the call of it. Like the presence file, the format is not
// documented, and Check refuses to start when it cannot be read. A type or a
// status that is not one of those agy writes today is an error, and not a turn
// that did not end: taken for that, a renamed answer would hold every delivery for
// good, and the human would be told they had interrupted the session.
func (l *Live) TurnEnded() (bool, error) {
	f, size, err := openRegular(l.transcript)
	if err != nil {
		return false, err
	}
	defer f.Close()
	from := max(0, size-maxRecord)
	b, err := io.ReadAll(io.NewSectionReader(f, from, size-from))
	if err != nil {
		return false, err
	}
	b = bytes.TrimRight(b, "\n")
	i := bytes.LastIndexByte(b, '\n')
	if i < 0 && from > 0 {
		return false, fmt.Errorf("its last record is longer than %d bytes", maxRecord)
	}
	var last struct {
		Type      string            `json:"type"`
		Status    string            `json:"status"`
		ToolCalls []json.RawMessage `json:"tool_calls"`
	}
	if err := json.Unmarshal(b[i+1:], &last); err != nil || last.Type == "" || last.Status == "" {
		return false, errors.New("its last record is not one parley knows how to read")
	}
	if !knownTypes[last.Type] || !knownStatuses[last.Status] {
		return false, fmt.Errorf("its last record is a %q with the status %q, which this parley, written for agy 1.6.6, does not know", reason(last.Type), reason(last.Status))
	}
	switch last.Type {
	case "PLANNER_RESPONSE":
		return last.Status == "DONE" && len(last.ToolCalls) == 0, nil
	case "CHECKPOINT":
		return last.Status == "DONE", nil
	}
	return false, nil
}

// Send posts text into the conversation as an agent message. There is no shell:
// the text is one argument. The address and the token reach agy in the
// environment this process was given. An error names the kind of failure and never
// quotes agy, whose words may hold the peer's text or the token: see refusal.
func (l *Live) Send(ctx context.Context, text string) error {
	call, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	cmd := exec.CommandContext(call, l.bin, "agentapi", "send-message", "--title", "parley", l.conversation, text)
	out := &limited{room: maxAnswer}
	cmd.Stdout = out
	cmd.WaitDelay = waitDelay
	runErr := cmd.Run()
	// The pipes outlived a call that had succeeded: see the Codex front's runner.
	if errors.Is(runErr, exec.ErrWaitDelay) {
		runErr = nil
	}
	var answer struct {
		Response struct {
			SendMessage struct {
				RecipientID string `json:"recipientId"`
			} `json:"sendMessage"`
		} `json:"response"`
		Error string `json:"error"`
	}
	jsonErr := json.Unmarshal(out.buf.Bytes(), &answer)
	switch {
	case call.Err() != nil && ctx.Err() == nil:
		return fmt.Errorf("%s agentapi send-message gave no answer within %s", l.bin, sendTimeout)
	case runErr != nil && answer.Error != "":
		return fmt.Errorf("%s agentapi send-message: %w: %s", l.bin, runErr, refusal(answer.Error))
	case runErr != nil:
		return fmt.Errorf("%s agentapi send-message: %w", l.bin, runErr)
	case jsonErr != nil:
		return fmt.Errorf("%s agentapi send-message exited 0 with an answer that is not the JSON expected", l.bin)
	case answer.Response.SendMessage.RecipientID != l.conversation:
		return fmt.Errorf("%s agentapi send-message exited 0 without naming this conversation as the recipient", l.bin)
	}
	return nil
}

// rpcCode finds the status code in agy's report of a failed call, as in "rpc error:
// code = Unavailable desc = …", and rpcCodes are gRPC's own names for them.
var (
	rpcCode  = regexp.MustCompile(`^rpc error: code = ([A-Za-z]+) desc = `)
	rpcCodes = []string{"Canceled", "Unknown", "InvalidArgument", "DeadlineExceeded", "NotFound", "AlreadyExists", "PermissionDenied",
		"ResourceExhausted", "FailedPrecondition", "Aborted", "OutOfRange", "Unimplemented", "Internal", "Unavailable", "DataLoss", "Unauthenticated"}
)

// refusal is what can be said of agy's words for a failed call without repeating
// any of them: the status code, when it is one gRPC defines.
func refusal(words string) string {
	if m := rpcCode.FindStringSubmatch(words); m != nil && slices.Contains(rpcCodes, m[1]) {
		return "agy's server answered " + m[1]
	}
	return "agy gave a reason, which is not repeated here because it can hold a message's text"
}

// reason is a name agy wrote, short enough to quote in an error and made safe as a
// diagnostic is.
func reason(s string) string {
	s = Diagnostic(s)
	if len(s) > maxReason {
		s = strings.ToValidUTF8(s[:maxReason], "") + "…"
	}
	return s
}

// limited keeps the first room bytes written to it and drops the rest. The buffer
// is not embedded: its ReadFrom would be promoted, and io.Copy would fill it past
// the bound through that.
type limited struct {
	buf  bytes.Buffer
	room int
}

func (b *limited) Write(p []byte) (int, error) {
	if keep := min(len(p), b.room-b.buf.Len()); keep > 0 {
		b.buf.Write(p[:keep])
	}
	return len(p), nil
}
