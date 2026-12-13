# Custom functions

# Create directory and cd into it
def --env mkcd [dir: string] {
    mkdir $dir
    cd $dir
}

# Quick ripgrep search (falls back to grep if rg not found)
def search [pattern: string, ...paths: string] {
    let targets = if ($paths | is-empty) { ["."] } else { $paths }
    if (which rg | is-not-empty) {
        rg $pattern ...$targets
    } else {
        grep -r $pattern ...$targets
    }
}

# Show PATH entries one per line (useful for debugging)
def path-show [] {
    $env.PATH | each { |p| print $p }
}

# Extract any archive by extension
def extract [file: path] {
    match ($file | path parse | get extension) {
        "gz"  => { tar xzf $file }
        "xz"  => { tar xJf $file }
        "bz2" => { tar xjf $file }
        "zip" => { unzip $file }
        "zst" => { tar --zstd -xf $file }
        _     => { error make { msg: $"Unknown extension: ($file)" } }
    }
}

# fzf-powered cd (jump into any dir under cwd)
def --env fcd [] {
    let target = (fd --type d --hidden --exclude .git | fzf)
    if ($target | is-not-empty) { cd $target }
}

# fzf-powered file open in helix
def fe [] {
    let target = (fd --type f --hidden --exclude .git | fzf --preview 'bat --color=always --style=numbers --line-range :200 {}')
    if ($target | is-not-empty) { hx $target }
}

# ─── dotfiles (Nix) ──────────────────────────────────────────────────────────

# Apply the dotfiles for this machine. Linux (non-NixOS) takes the Home Manager
# profile: linux-gui or linux-headless (default, same as bootstrap/linux.sh).
def nix-apply [profile?: string] {
    cd ~/.local/share/dotfiles

    # Flakes ignore files Git does not know about.
    let untracked = (git ls-files --others --exclude-standard | lines)
    if ($untracked | is-not-empty) {
        print "Untracked files (ignored by the flake):"
        $untracked | each { |f| print $"  ($f)" }
        if (input "git add them? [y/N] ") in ["y" "Y"] { git add ...$untracked }
    }

    if $nu.os-info.name == "macos" {
        ./bootstrap/darwin.sh
    } else if ("/etc/NIXOS" | path exists) {
        sudo nixos-rebuild switch --flake .#nixos
    } else {
        ./bootstrap/linux.sh ($profile | default "linux-headless")
    }
}

# Pull the shared dotfiles, then apply only if the fast-forward succeeds.
def nix-pull [profile?: string] {
    cd ~/.local/share/dotfiles
    let pulled = (do { ^git pull --ff-only } | complete)
    print -n $pulled.stdout
    print -en $pulled.stderr
    if $pulled.exit_code != 0 {
        error make { msg: "Git pull failed; configuration was not applied." }
    }
    nix-apply $profile
}

# Update all flake inputs and the official Codex binary, then apply.
def nix-update [profile?: string] {
    cd ~/.local/share/dotfiles
    with-env (github-nix-config) {
        let updated = (do { ^nix flake update } | complete)
        print -n $updated.stdout
        print -en $updated.stderr
        if $updated.exit_code != 0 {
            error make { msg: "Flake update failed; configuration was not applied." }
        }
        update-codex-binary
    }
    nix-apply $profile
}

# Run from the repository root. By default the llm-agents input picks the
# version, and the pin never moves backwards. --version pins a release
# directly, such as one llm-agents has not packaged yet. The file pins each
# official archive's contents for every host, whichever machine runs this.
def update-codex-binary [--version: string] {
    let manifest = "packages/codex-binary/source.json"
    let current = (open $manifest)
    let version = if $version != null { $version } else {
        let evaluated = (do {
            ^nix --extra-experimental-features "nix-command flakes" eval --impure --raw --expr '(builtins.getFlake (toString ./.)).inputs.llm-agents.packages.x86_64-linux.codex.version'
        } | complete)
        if $evaluated.exit_code != 0 {
            error make { msg: $"Could not determine the pinned Codex version: ($evaluated.stderr)" }
        }
        let wanted = ($evaluated.stdout | str trim)
        if ($wanted =~ '^\d+\.\d+\.\d+$') and (version-older $wanted $current.version) {
            print $"Keeping Codex ($current.version); llm-agents still has ($wanted)."
            $current.version
        } else { $wanted }
    }
    if $version !~ '^\d+\.\d+\.\d+$' {
        error make { msg: $"Unexpected Codex version: ($version)" }
    }

    # Nix system -> official release target; keep in sync with default.nix.
    let targets = {
        x86_64-linux: "x86_64-unknown-linux-musl"
        aarch64-linux: "aarch64-unknown-linux-musl"
        aarch64-darwin: "aarch64-apple-darwin"
    }
    let pinned = ($current.hashes? | default {} | columns | sort)
    if $current.version == $version and $pinned == ($targets | columns | sort) { return }

    print $"Fetching official Codex ($version)..."
    let hashes = ($targets | transpose system target | reduce --fold {} {|it, acc|
        let url = $"https://github.com/openai/codex/releases/download/rust-v($version)/codex-package-($it.target).tar.gz"
        let fetched = (do {
            ^nix --extra-experimental-features nix-command store prefetch-file --json --hash-type sha256 $url
        } | complete)
        if $fetched.exit_code != 0 {
            error make { msg: $"Codex download failed; binary pin was not changed: ($fetched.stderr)" }
        }
        let hash = ($fetched.stdout | from json | get hash)
        if $hash !~ '^sha256-[A-Za-z0-9+/]{43}=$' {
            error make { msg: "Codex download returned an invalid SHA-256 hash; binary pin was not changed." }
        }
        $acc | insert $it.system $hash
    })
    let temporary = $"($manifest).(random uuid).tmp"
    try {
        {version: $version, hashes: $hashes} | to json --indent 2 | save $temporary
        mv -f $temporary $manifest
    } catch {|err|
        if ($temporary | path exists) { rm $temporary }
        error make { msg: $"Could not save the Codex binary pin: ($err.msg)" }
    }
}

# Whether version a (x.y.z) is older than version b.
def version-older [a: string, b: string] {
    let x = ($a | split row "." | into int)
    let y = ($b | split row "." | into int)
    for i in 0..2 {
        if ($x | get $i) != ($y | get $i) { return (($x | get $i) < ($y | get $i)) }
    }
    false
}

# Pass the gh token to Nix so GitHub API calls are not rate limited as
# anonymous requests (60/hour per IP). The token is never written to disk.
def github-nix-config [] {
    let token = (do { gh auth token } | complete)
    if $token.exit_code != 0 { return {} }
    let tokens = $"access-tokens = github.com=($token.stdout | str trim)"
    { NIX_CONFIG: ([$env.NIX_CONFIG? $tokens] | compact | str join "\n") }
}

# Remove the dotfiles from this Linux machine (see bootstrap/uninstall.sh).
# --nix also uninstalls Nix itself.
def nix-uninstall [--nix] {
    let args = if $nix { ["--nix"] } else { [] }
    ^~/.local/share/dotfiles/bootstrap/uninstall.sh ...$args
}

# Delete old generations and unused store paths.
def nix-clean [] {
    nix-collect-garbage -d
    sudo nix-collect-garbage -d
}
