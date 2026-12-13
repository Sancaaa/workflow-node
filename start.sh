#!/bin/sh
# Copied from infra-node start.sh on 2026-12-03, trimmed for workflow-node (the Caddy part follows orchestra-node's start.sh).
#
# Sets up (and updates) workflow-node on a Linux machine from a git clone.
#
#   sudo sh start.sh                                     build, install and (re)start the service (migrates factory-node if found)
#   sudo sh start.sh admin [NAME]                        create the first administrator (asks for a password)
#   sudo sh start.sh caddy workflow.example.com          add its block to Caddy (keeps the other blocks)
#   sudo sh start.sh caddy-redirect OLD NEW              rewrite OLD's Caddy block to 301-redirect to https://NEW
#   sudo sh start.sh deploy-wrapper                      install /usr/local/sbin/deploy-service for CI/CD
#   sh start.sh status                                   is it running?
#   sh start.sh logs                                     follow the server's log
#
# To update later:  git pull && sudo sh start.sh
#
# What it puts where (the data folder is the only thing to keep):
#   /usr/local/bin/workflow-node          the server program (with the web page inside)
#   /var/lib/workflow-node/               the database (and later the GitHub token files)
#   /etc/systemd/system/workflow-node.service
#
# It is safe to run again: it rebuilds, replaces the program and restarts. It never
# touches the database.

BIN=/usr/local/bin/workflow-node
DATA_DIR=/var/lib/workflow-node
SERVICE_USER=workflow-node
SERVICE_NAME=workflow-node
LISTEN=127.0.0.1:8100
# Only needed to start building: Go downloads the exact version go.mod asks for.
GO_BOOTSTRAP=1.23.4

say() { printf '%s\n' "$*"; }
die() { printf 'start: %s\n' "$*" >&2; exit 1; }

need_root() {
    [ "$(id -u)" = "0" ] || die "run this as root: sudo sh start.sh $*"
}

# Go keeps its build cache under $HOME, and some ways of becoming root leave it unset.
[ -n "${HOME:-}" ] || HOME=/root
export HOME

# Everything is done from the folder this script is in, whatever folder the person
# was in when they ran it.
cd "$(dirname "$0")" || die "cannot enter the project folder"
ROOT=$(pwd)
[ -f go.mod ] || die "$ROOT is not the workflow-node project (no go.mod)"
if [ -d cmd/workflow-node ]; then
    CMD_PKG=./cmd/workflow-node
elif [ -d cmd/factory-node ]; then
    CMD_PKG=./cmd/factory-node
else
    die "$ROOT is not the workflow-node project (no cmd/workflow-node)"
fi

# ---------------------------------------------------------------- go

# have_go says whether a usable go is on the PATH. Any go from 1.21 on can fetch
# the toolchain go.mod needs by itself; older ones cannot.
have_go() {
    command -v go >/dev/null 2>&1 || return 1
    version=$(go env GOVERSION 2>/dev/null) || return 1   # "go1.23.4"
    minor=${version#go1.}
    minor=${minor%%.*}
    case "$minor" in ''|*[!0-9]*) return 1 ;; esac
    [ "$minor" -ge 21 ]
}

install_go() {
    case "$(uname -m)" in
        x86_64|amd64) goarch=amd64 ;;
        aarch64|arm64) goarch=arm64 ;;
        *) die "unsupported processor $(uname -m): install Go from go.dev/dl yourself, then run this again" ;;
    esac
    command -v curl >/dev/null 2>&1 || die "curl is needed to download Go: apt-get install -y curl"
    say "Installing Go $GO_BOOTSTRAP into /usr/local/go (it then fetches the exact version this project needs)..."
    tmp=$(mktemp -d) || die "cannot make a temporary folder"
    curl -fsSL "https://go.dev/dl/go$GO_BOOTSTRAP.linux-$goarch.tar.gz" -o "$tmp/go.tgz" || { rm -rf "$tmp"; die "could not download Go"; }
    rm -rf /usr/local/go
    tar -C /usr/local -xzf "$tmp/go.tgz" || { rm -rf "$tmp"; die "could not unpack Go"; }
    rm -rf "$tmp"
}

ensure_go() {
    if ! have_go; then
        [ -x /usr/local/go/bin/go ] || install_go
        PATH="/usr/local/go/bin:$PATH"
        export PATH
        have_go || { install_go; have_go || die "Go is still not usable"; }
    fi
    say "Using $(go version)"
}

# ----------------------------------------------------------- install

install_all() {
    need_root
    command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ] || die "systemd was not found: this script installs a systemd service"
    ensure_go

    # No C compiler needed: the SQLite driver is pure Go.
    CGO_ENABLED=0
    export CGO_ENABLED

    tmp=$(mktemp -d) || die "cannot make a temporary folder"
    say "Building workflow-node..."
    if ! go build -trimpath -ldflags "-s -w" -o "$tmp/workflow-node" "$CMD_PKG"; then
        rm -rf "$tmp"
        die "the build failed"
    fi

    # service install migrates any legacy factory-node install idempotently,
    # creates the workflow-node user and /var/lib/workflow-node (0700), copies
    # the binary atomically to /usr/local/bin/workflow-node, writes the systemd
    # unit, and restarts the service.
    if ! "$tmp/workflow-node" service install -listen "$LISTEN"; then
        rm -rf "$tmp"
        journalctl -u "$SERVICE_NAME" -n 20 --no-pager
        die "service install failed (the log is above)"
    fi
    rm -rf "$tmp"

    say ""
    say "Next (the first time):"
    say "  1. sudo sh start.sh admin                      create the first administrator"
    say "  2. sudo sh start.sh caddy workflow.example.com HTTPS, so you can reach it from outside"
    say "  3. log in: you set up an authenticator app (TOTP) at the first login"
}

# ------------------------------------------------------------- admin

# run_as_service_user runs a command as the service's user, with the terminal
# still attached (the password is asked for there). runuser, unlike sudo, needs
# no configuration and is always there where systemd is.
run_as_service_user() {
    if command -v runuser >/dev/null 2>&1; then
        runuser -u "$SERVICE_USER" -- "$@"
    else
        sudo -u "$SERVICE_USER" "$@"
    fi
}

make_admin() {
    need_root admin
    [ -x "$BIN" ] || die "the server is not installed yet: run  sudo sh start.sh  first"
    name=${1:-admin}
    case "$name" in *[!A-Za-z0-9._-]*|'') die "use letters, digits, dot, dash or underscore in the user name" ;; esac
    say "Creating the administrator \"$name\"..."
    # From /: the service's user may not be allowed to enter the folder this script is in.
    (cd / && run_as_service_user "$BIN" user create --admin -data "$DATA_DIR" "$name")
}

# ------------------------------------------------------------- caddy

valid_domain() {
    case "$1" in
        *[!A-Za-z0-9.-]*|.*|-*|*..*|*.) return 1 ;;
        *.*) return 0 ;;
        *) return 1 ;;
    esac
}

install_caddy() {
    command -v caddy >/dev/null 2>&1 && return 0
    command -v apt-get >/dev/null 2>&1 || die "Caddy is not installed, and this is not Debian or Ubuntu: install it from caddyserver.com/docs/install, then run this again"
    say "Installing Caddy from its official package repository..."
    apt-get update -y >/dev/null
    apt-get install -y debian-keyring debian-archive-keyring apt-transport-https curl gpg >/dev/null || die "could not install Caddy's prerequisites"
    curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' | gpg --dearmor --yes -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg || die "could not fetch Caddy's signing key"
    curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' -o /etc/apt/sources.list.d/caddy-stable.list || die "could not add Caddy's repository"
    chmod o+r /usr/share/keyrings/caddy-stable-archive-keyring.gpg /etc/apt/sources.list.d/caddy-stable.list
    apt-get update -y >/dev/null
    apt-get install -y caddy >/dev/null || die "could not install Caddy"
}

caddy_block() {
    cat <<EOF
$1 {
	reverse_proxy $LISTEN

	header Strict-Transport-Security "max-age=31536000"
}
EOF
}

caddy_redirect_block() {
    cat <<EOF
$1 {
	redir https://$2{uri} permanent
}
EOF
}

validate_and_reload_caddy() {
    backup=$1
    if ! caddy validate --config /etc/caddy/Caddyfile >/dev/null; then
        # Do not leave the other tools' sites behind a broken file.
        if [ -n "$backup" ]; then
            cp "$backup" /etc/caddy/Caddyfile
            die "the new /etc/caddy/Caddyfile is not valid, so the old one was put back from $backup"
        fi
        die "/etc/caddy/Caddyfile is not valid (check it before reloading Caddy)"
    fi
    systemctl enable caddy >/dev/null 2>&1
    systemctl reload caddy 2>/dev/null || systemctl restart caddy || { journalctl -u caddy -n 20 --no-pager; die "Caddy did not start (the log is above)"; }
}

setup_caddy() {
    need_root caddy
    domain=${1:-}
    [ -n "$domain" ] || die "give your domain name: sudo sh start.sh caddy workflow.example.com"
    valid_domain "$domain" || die "\"$domain\" is not a plain domain name with a dot in it"

    install_caddy
    mkdir -p /etc/caddy

    # The VPS has one Caddy for all the tools (headnode, infra-node, ...), so the
    # file is only ever added to, never replaced, unless there is nothing of
    # ours or anybody's in it (no file, or Caddy's own default :80 example).
    backup=
    if [ ! -f /etc/caddy/Caddyfile ] || grep -q '^:80 {' /etc/caddy/Caddyfile; then
        if [ -f /etc/caddy/Caddyfile ]; then
            backup="/etc/caddy/Caddyfile.bak.$(date +%Y%m%d%H%M%S)"
            cp /etc/caddy/Caddyfile "$backup"
        fi
        caddy_block "$domain" > /etc/caddy/Caddyfile
    elif grep -q "^${domain}[[:space:]]*{" /etc/caddy/Caddyfile; then
        say "/etc/caddy/Caddyfile already has a block for $domain; keeping it as is."
    else
        backup="/etc/caddy/Caddyfile.bak.$(date +%Y%m%d%H%M%S)"
        cp /etc/caddy/Caddyfile "$backup"
        say "Keeping the existing sites in /etc/caddy/Caddyfile (backup: $backup) and adding $domain..."
        printf '\n' >> /etc/caddy/Caddyfile
        caddy_block "$domain" >> /etc/caddy/Caddyfile
    fi

    validate_and_reload_caddy "$backup"
    say ""
    say "Caddy is serving https://$domain and getting its certificate."
    say "That needs the domain's DNS record to point at this machine, and ports 80 and 443 open."
    say "If you use ufw:  ufw allow 80,443/tcp"
}

setup_caddy_redirect() {
    need_root caddy-redirect
    old_domain=${1:-}
    new_domain=${2:-}
    [ -n "$old_domain" ] && [ -n "$new_domain" ] || die "usage: sudo sh start.sh caddy-redirect OLD_DOMAIN NEW_DOMAIN"
    valid_domain "$old_domain" || die "\"$old_domain\" is not a plain domain name with a dot in it"
    valid_domain "$new_domain" || die "\"$new_domain\" is not a plain domain name with a dot in it"
    [ "$old_domain" != "$new_domain" ] || die "old and new domains must differ"
    [ -f /etc/caddy/Caddyfile ] || die "/etc/caddy/Caddyfile does not exist yet"

    backup="/etc/caddy/Caddyfile.bak.$(date +%Y%m%d%H%M%S)"
    cp /etc/caddy/Caddyfile "$backup"
    tmp=$(mktemp) || die "cannot make a temporary file"

    if ! awk -v old="$old_domain" -v new="$new_domain" '
        function brace_delta(s,    n, i, ch) {
            n = 0
            for (i = 1; i <= length(s); i++) {
                ch = substr(s, i, 1)
                if (ch == "{") n++
                else if (ch == "}") n--
            }
            return n
        }
        BEGIN { in_block = 0; depth = 0; replaced = 0 }
        {
            if (in_block) {
                depth += brace_delta($0)
                if (depth <= 0) {
                    in_block = 0
                    depth = 0
                }
                next
            }
            if ($0 ~ "^[[:space:]]*#") {
                print
                next
            }
            line = $0
            sub(/^[[:space:]]+/, "", line)
            if (index(line, old) == 1) {
                rest = substr(line, length(old) + 1)
                if (rest ~ /^[[:space:]]*\{/) {
                    printf "%s {\n\tredir https://%s{uri} permanent\n}\n", old, new
                    replaced = 1
                    depth = brace_delta($0)
                    if (depth > 0) in_block = 1
                    next
                }
            }
            print
        }
        END {
            if (!replaced) {
                printf "\n%s {\n\tredir https://%s{uri} permanent\n}\n", old, new
            }
        }
    ' /etc/caddy/Caddyfile > "$tmp"; then
        rm -f "$tmp"
        die "failed to rewrite /etc/caddy/Caddyfile"
    fi

    mv "$tmp" /etc/caddy/Caddyfile
    validate_and_reload_caddy "$backup"
    say "Caddy now redirects https://$old_domain -> https://$new_domain (301 permanent, backup: $backup)."
}

# ------------------------------------------------------------- deploy wrapper

install_deploy_wrapper() {
    need_root deploy-wrapper
    [ -f "$ROOT/scripts/deploy-service.sh" ] || die "missing $ROOT/scripts/deploy-service.sh"
    mkdir -p /usr/local/sbin
    install -o root -g root -m 0755 "$ROOT/scripts/deploy-service.sh" /usr/local/sbin/deploy-service || die "could not install /usr/local/sbin/deploy-service"
    say "Installed /usr/local/sbin/deploy-service (root:root, mode 0755)."
    say "Ensure limited user 'deployer' exists with SSH key auth and sudoers rule:"
    say "  deployer ALL=(root) NOPASSWD: /usr/local/sbin/deploy-service *"
}

# ------------------------------------------------------------- the rest

case "${1:-install}" in
    install|update) install_all ;;
    admin)          shift; make_admin "$@" ;;
    caddy)          shift; setup_caddy "$@" ;;
    caddy-redirect) shift; setup_caddy_redirect "$@" ;;
    deploy-wrapper) install_deploy_wrapper ;;
    status)
        systemctl status "$SERVICE_NAME" --no-pager || true
        say ""
        if command -v curl >/dev/null 2>&1; then
            curl -fsS -o /dev/null -w "http://$LISTEN answers with HTTP %{http_code}\n" "http://$LISTEN/" || say "nothing answers on $LISTEN"
        fi
        ;;
    logs)           exec journalctl -u "$SERVICE_NAME" -f ;;
    -h|--help|help) sed -n '4,23p' "$0" ;;
    *)              die "unknown command \"$1\" (try: install, admin, caddy, caddy-redirect, deploy-wrapper, status, logs)" ;;
esac
