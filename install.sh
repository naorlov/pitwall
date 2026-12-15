#!/bin/sh
# curl -fsSL https://raw.githubusercontent.com/naorlov/pitwall/main/install.sh | sh
set -e
dir=${PITWALL_CLONE_DIR:-$HOME/.local/share/pitwall}

if [ -d "$dir/.git" ]; then
    git -C "$dir" pull -q --ff-only
else
    git clone -q https://github.com/naorlov/pitwall "$dir"
fi

# pitwall is one Go binary, built from the clone, and garage, its disk browser, another.
if ! command -v go >/dev/null; then
    echo "pitwall needs Go 1.26 or newer to build; install it from https://go.dev/dl, then run this again."
    exit 1
fi
(cd "$dir" && go build -o build/pitwall ./cmd/pitwall && go build -o build/garage ./cmd/garage)

# Symlinks each file into the directory, unless what is there already resolves to that file, so a
# relative link, such as one a dotfiles repo tracks, isn't rewritten as absolute.
link_into() {
    destination=$1
    shift
    for file; do
        [ "$destination/${file##*/}" -ef "$file" ] || ln -sf "$file" "$destination/"
    done
}

mkdir -p ~/.claude/bin "${XDG_STATE_HOME:-$HOME/.local/state}/pitwall"
link_into ~/.claude/bin "$dir/build/pitwall" "$dir/build/garage" "$dir/bin/pitwall-inbox-wait"

# Also on PATH, so `pitwall` runs from anywhere: the first of these that is on PATH and
# writable, never with sudo.
bin_dir=
for candidate in /usr/local/bin "$HOME/.local/bin" "$HOME/bin"; do
    case ":$PATH:" in *":$candidate:"*) [ -w "$candidate" ] && bin_dir=$candidate && break ;; esac
done
if [ -n "$bin_dir" ]; then
    link_into "$bin_dir" "$dir/build/pitwall" "$dir/build/garage" "$dir/bin/pitwall-inbox-wait"
else
    echo "No writable directory on PATH among /usr/local/bin, ~/.local/bin and ~/bin; run pitwall as ~/.claude/bin/pitwall, or add ~/.claude/bin to PATH."
fi

python3 - <<'EOF'
import json
import shlex
from pathlib import Path

path = Path.home() / ".claude" / "settings.json"
settings = json.loads(path.read_text()) if path.exists() else {}
# The hook commands an earlier install added, which ran scripts that now only start the binary.
replaced_hook_commands = {"~/.claude/hooks/pitwall-gate.py": "~/.claude/bin/pitwall gate", "~/.claude/hooks/pitwall-start.sh": "~/.claude/bin/pitwall start"}
gate, start = "~/.claude/bin/pitwall gate", "~/.claude/bin/pitwall start"
for event, matcher, command in (("Stop", None, gate), ("PreToolUse", None, gate), ("PostToolUse", "Write|Edit", gate), ("SessionStart", None, start)):
    groups = settings.setdefault("hooks", {}).setdefault(event, [])
    for group in groups:
        for hook in group.get("hooks", []):
            hook["command"] = replaced_hook_commands.get(hook.get("command"), hook.get("command"))
    if not any(hook.get("command") == command for group in groups for hook in group.get("hooks", [])):
        groups.append({**({"matcher": matcher} if matcher else {}), "hooks": [{"type": "command", "command": command}]})
# Claude Code hands its rate limits only to the status line command, so pitwall's takes them for the
# pane, wrapping a status line already set so it still shows.
status_line = "~/.claude/bin/pitwall statusline"
current = settings.get("statusLine") or {}
if not current.get("command"):
    settings["statusLine"] = {**current, "type": "command", "command": status_line}
elif current.get("type", "command") == "command" and "pitwall statusline" not in current["command"]:
    current["command"] = f"{status_line} -- {shlex.quote(current['command'])}"
path.write_text(json.dumps(settings, indent=2) + "\n")
EOF

# Claude Code reads an @<path> line in CLAUDE.md as an import, so updating the clone updates
# the instructions without reinstalling. Add none when CLAUDE.md already imports a
# clone's instructions.md (written with ~ or another path; the repo was named status-pane,
# and a clone may still be), or still has the
# `## Live session status` section an earlier install copied in, so the rules aren't loaded twice.
if ! grep -qsE '^@.*(pitwall|status-pane).*/instructions\.md$' ~/.claude/CLAUDE.md \
    && ! grep -qs "^## Live session status" ~/.claude/CLAUDE.md; then
    printf '\n@%s\n' "$dir/instructions.md" >> ~/.claude/CLAUDE.md
fi

if command -v claude >/dev/null; then
    claude plugin marketplace add "$dir" >/dev/null 2>&1 || true
    claude plugin install pitwall-inbox@pitwall >/dev/null
    claude plugin install pitwall-request-view@pitwall >/dev/null
else
    echo "Claude Code not found; install the plugins later with: claude plugin install pitwall-inbox@pitwall pitwall-request-view@pitwall"
fi

# Kimi Code and pi read an AGENTS.md, which has no imports, so it is a link to the instructions
# when it can be, and otherwise keeps a copy between markers that every install rewrites.
link_instructions() {
    AGENTS_FILE=$1 INSTRUCTIONS=$dir/instructions.md python3 - <<'EOF'
import os
import re
from pathlib import Path

agents, instructions = Path(os.environ["AGENTS_FILE"]), Path(os.environ["INSTRUCTIONS"])
if not agents.exists() or (agents.is_symlink() and agents.resolve().name == "instructions.md"):
    agents.unlink(missing_ok=True)
    agents.parent.mkdir(parents=True, exist_ok=True)
    agents.symlink_to(instructions)
else:
    marked = f"<!-- pitwall -->\n{instructions.read_text().strip()}\n<!-- /pitwall -->"
    current = agents.read_text()
    updated, replaced = re.subn(r"<!-- pitwall -->.*?<!-- /pitwall -->", lambda _: marked, current, flags=re.S)
    agents.write_text(updated if replaced else current.rstrip("\n") + "\n\n" + marked + "\n")
EOF
}

if command -v kimi >/dev/null; then
    PITWALL_CLONE_DIR=$dir KIMI_VERSION=$(kimi --version 2>/dev/null) python3 - <<'EOF'
import os
import re
from pathlib import Path

clone = os.environ["PITWALL_CLONE_DIR"]
state_dir = Path(os.environ.get("XDG_STATE_HOME") or Path.home() / ".local" / "state") / "pitwall"
kimi_dir = Path(os.environ.get("KIMI_CODE_HOME") or Path.home() / ".kimi-code")
# The version the tests' fixtures were recorded from: Kimi Code's session files are undocumented.
TESTED_VERSION = (2, 9, 1)

found = re.search(r"(\d+)\.(\d+)\.(\d+)", os.environ.get("KIMI_VERSION", ""))
version = tuple(int(part) for part in found.groups()) if found else None
if version and version < (2, 9, 0):
    print("pitwall needs Kimi Code 2.9.0 or newer; update it with: npm install -g @moonshot-ai/kimi-code")
elif version and version > TESTED_VERSION:
    print(f"pitwall was tested with Kimi Code {'.'.join(map(str, TESTED_VERSION))}; if the pane stops following Kimi sessions, a newer version changed the files it reads.")

# config.toml holds the API key, so it is only ever appended to, which keeps its mode.
config = kimi_dir / "config.toml"
text = config.read_text() if config.exists() else ""
# An earlier install's hooks ran hooks/pitwall-gate.py, which now only starts the binary.
if "pitwall-gate.py" not in text and "pitwall' gate" not in text:
    gate, start = f"'{clone}/build/pitwall' gate --agent kimi", f"'{clone}/build/pitwall' start --agent kimi"
    hooks = [("SessionStart", "startup", start), ("Stop", None, gate), ("PostToolUse", "^(Write|Edit)$", gate), ("PreToolUse", None, gate)]
    block = "\n# pitwall's hooks, and the rules that let its status writes run without asking. Added by its install.sh.\n"
    for event, matcher, command in hooks:
        block += f'[[hooks]]\nevent = "{event}"\n' + (f'matcher = "{matcher}"\n' if matcher else "") + f'command = "{command}"\n\n'
    for tool in ("Write", "Edit"):
        block += f'[[permission.rules]]\ndecision = "allow"\npattern = "{tool}({state_dir}/**)"\n\n'
    kimi_dir.mkdir(exist_ok=True)
    with config.open("a") as file:
        file.write(("" if text.endswith("\n") or not text else "\n") + block)
    print("Kimi Code sessions started from now on run pitwall's hooks.")
EOF
    link_instructions "${KIMI_CODE_HOME:-$HOME/.kimi-code}/AGENTS.md"
fi

# pi has no hook config: pitwall's extension asks the hooks, installed as a pi package from the
# clone, so the extension and the binary it runs stay the same version.
if command -v pi >/dev/null; then
    pi install "$dir" >/dev/null
    PITWALL_CLONE_DIR=$dir PI_VERSION=$(pi --version 2>/dev/null) python3 - <<'PI'
import json
import os
import re
import tomllib
from pathlib import Path

clone = Path(os.environ["PITWALL_CLONE_DIR"])
pi_dir = Path(os.environ.get("PI_CODING_AGENT_DIR") or Path.home() / ".pi" / "agent")
kimi_dir = Path(os.environ.get("KIMI_CODE_HOME") or Path.home() / ".kimi-code")
# The version pitwall's extension was tested with: pi's extension API changes often.
TESTED_VERSION = (1, 10, 0)

found = re.search(r"(\d+)\.(\d+)\.(\d+)", os.environ.get("PI_VERSION", ""))
if found and tuple(int(part) for part in found.groups()) > TESTED_VERSION:
    print(f"pitwall was tested with pi {'.'.join(map(str, TESTED_VERSION))}; if pi sessions stop showing in the pane, a newer pi changed its extension API.")


def read_json(path: Path):
    try:
        return json.loads(path.read_text())
    except (OSError, ValueError):
        return None


def update_json(path: Path, change) -> None:
    """Applies change to the file's object, or to a new one when there is no file; a file that isn't
    a JSON object is left alone."""
    current = read_json(path) if path.exists() else {}
    if isinstance(current, dict) and change(current):
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(json.dumps(current, indent=2) + "\n")


# pi's kimi-coding provider uses the Kimi Code subscription, and signs in on kimi.com unless told
# otherwise; Kimi Code's own config knows the account's region.
try:
    kimi_provider = tomllib.loads((kimi_dir / "config.toml").read_text())["providers"]["managed:kimi-code"]
except (OSError, ValueError, KeyError, TypeError):
    kimi_provider = {}
base_url = kimi_provider.get("base_url") if isinstance(kimi_provider, dict) else None


def set_kimi_base_url(models: dict) -> bool:
    provider = models.setdefault("providers", {}).setdefault("kimi-coding", {})
    if not isinstance(provider, dict) or provider.get("baseUrl"):
        return False
    provider["baseUrl"] = base_url
    return True


if base_url:
    update_json(pi_dir / "models.json", set_kimi_base_url)


def set_default_provider(settings: dict) -> bool:
    if "defaultProvider" in settings:
        return False
    settings["defaultProvider"] = "kimi-coding"
    return True


update_json(pi_dir / "settings.json", set_default_provider)
if "kimi-coding" not in (read_json(pi_dir / "auth.json") or {}):
    print("pi runs on your Kimi Code subscription once signed in: run pi, then /login kimi-coding")
PI
    link_instructions "${PI_CODING_AGENT_DIR:-$HOME/.pi/agent}/AGENTS.md"
fi

# Sessions from before session folders keep their files side by side in the state dir, as <id>.md.
if ls "${XDG_STATE_HOME:-$HOME/.local/state}"/pitwall/*.md >/dev/null 2>&1; then
    echo "The state dir still has files laid out as before session folders: stop every pitwall pane and agent session, then run: pitwall migrate"
fi

echo "pitwall installed. Ask the agent to watch the status, then run: pitwall"
