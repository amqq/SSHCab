package cluster

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/textutil"
)

// The launcher starts the user's login shell with hooks that print the
// command markers. It is uploaded to a private temporary file over a
// separate SSH session and run with "sh <file>" in the PTY; it deletes
// itself and the files it creates.
//
//   - zsh (when $SHELL is zsh): a temporary ZDOTDIR whose startup files
//     source the user's own files and then add preexec/precmd hooks.
//   - bash (otherwise, when installed): an rc file that loads the login
//     files the way a login shell does and then adds PS0/PROMPT_COMMAND
//     (bash 4.4 and later; older versions run without comparison).
//   - anything else: the login shell without hooks ("N" marker).
const launcherTemplate = `rm -f "$0"
d=$(mktemp -d 2>/dev/null || mktemp -d -t sshcab 2>/dev/null) || d=
if [ -n "$d" ]; then
  z=
  case "${SHELL-}" in */zsh) z=$(command -v zsh 2>/dev/null) ;; esac
  if [ -n "$z" ]; then
    for f in zshenv zprofile zshrc; do
      { printf '%s\n' 'ZDOTDIR=$__SC_UZ' "[[ -r \$ZDOTDIR/.$f ]] && . \$ZDOTDIR/.$f" '__SC_UZ=$ZDOTDIR; ZDOTDIR=$__SC_D'; } > "$d/.$f"
    done
    cat >> "$d/.zshrc" <<'__SC_EOF'
__sc_pre() { __sc_run=1; __sc_cmd=$1; printf '\033]6973;@TOK@;C\007'; }
__sc_pcmd() {
  local e=$?
  if [[ -n ${__sc_run-} ]]; then
    __sc_run=
    local c=${__sc_cmd//[[:cntrl:]]/ }
    printf '\033]6973;@TOK@;D;%s;%s\007' "$e" "${c[1,200]}"
  fi
  return $e
}
preexec_functions+=(__sc_pre)
precmd_functions=(__sc_pcmd $precmd_functions)
__SC_EOF
    cat > "$d/.zlogin" <<'__SC_EOF'
ZDOTDIR=$__SC_UZ
[[ -r $ZDOTDIR/.zlogin ]] && . $ZDOTDIR/.zlogin
rm -rf -- "$__SC_D"; unset __SC_D __SC_UZ
printf '\033]6973;@TOK@;R\007'
__SC_EOF
    exec env __SC_D="$d" __SC_UZ="${ZDOTDIR:-$HOME}" ZDOTDIR="$d" "$z" -l
  fi
  b=$(command -v bash 2>/dev/null)
  if [ -n "$b" ]; then
    cat > "$d/rc" <<'__SC_EOF'
__sc_d=$__SC_D; unset __SC_D
[ -r /etc/profile ] && . /etc/profile
__sc_p=
for __sc_f in ~/.bash_profile ~/.bash_login ~/.profile; do
  if [ -r "$__sc_f" ]; then __sc_p=$__sc_f; break; fi
done
if [ -n "$__sc_p" ]; then
  . "$__sc_p"
  grep -q bashrc "$__sc_p" 2>/dev/null || { [ -r ~/.bashrc ] && . ~/.bashrc; }
else
  [ -r ~/.bashrc ] && . ~/.bashrc
fi
unset __sc_f __sc_p
rm -rf -- "$__sc_d"; unset __sc_d
if [ "${BASH_VERSINFO[0]}" -lt 4 ] || { [ "${BASH_VERSINFO[0]}" -eq 4 ] && [ "${BASH_VERSINFO[1]}" -lt 4 ]; }; then
  printf '\033]6973;@TOK@;N\007' # PS0 needs bash 4.4: no comparison
  return 0 2>/dev/null
fi
__sc_pc() {
  local e=$? h
  if [ -n "${__sc_run-}" ]; then
    __sc_run=
    h=$(HISTTIMEFORMAT= builtin history 1)
    h=${h//[$'\001'-$'\037']/ }
    [[ $h =~ ^\ *[0-9]+\*?\ +(.*)$ ]] && h=${BASH_REMATCH[1]}
    printf '\033]6973;@TOK@;D;%s;%s\007' "$e" "${h:0:200}"
  fi
  return $e
}
PROMPT_COMMAND="__sc_pc${PROMPT_COMMAND:+;$PROMPT_COMMAND}"
PS0='${__sc_z[__sc_run=1]-}\e]6973;@TOK@;C\a'"${PS0-}"
printf '\033]6973;@TOK@;R\007'
__SC_EOF
    exec env __SC_D="$d" "$b" --rcfile "$d/rc" -i
  fi
  rm -rf -- "$d"
fi
printf '\033]6973;@TOK@;N\007'
exec "${SHELL:-/bin/sh}" -l
`

func launcherScript(tok string) []byte {
	return []byte(strings.ReplaceAll(launcherTemplate, "@TOK@", tok))
}

// uploadCmd stores stdin in a new private temporary file and prints its
// path. It is wrapped in sh -c so it works whatever the login shell is.
const uploadCmd = `sh -c 'umask 077; f=$(mktemp 2>/dev/null || mktemp -t sshcab) && cat > "$f" && echo "$f"'`

// startShell uploads the launcher and starts it in a PTY.
func startShell(ctx context.Context, c *sshx.Client, tok string, cols, rows int) (*sshx.Shell, error) {
	var out, errOut bytes.Buffer
	script := launcherScript(tok)
	code, err := c.Stream(ctx, uploadCmd, sshx.StreamOptions{
		Stdin: func(w io.WriteCloser) {
			_, _ = w.Write(script)
			_ = w.Close()
		},
		Stdout: &out, Stderr: &errOut,
	})
	if err != nil {
		return nil, fmt.Errorf("upload the shell launcher: %w", err)
	}
	path := strings.TrimSpace(out.String())
	if code != 0 || path == "" {
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = fmt.Sprintf("exit code %d", code)
		}
		return nil, fmt.Errorf("upload the shell launcher: %s", textutil.Cut(msg, 200))
	}
	if strings.ContainsAny(path, "'\n\r") {
		return nil, errors.New("upload the shell launcher: unexpected temporary file name")
	}
	return c.OpenPTY("sh '"+path+"'", cols, rows)
}
