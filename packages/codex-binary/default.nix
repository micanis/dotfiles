{
  lib,
  stdenvNoCC,
  fetchurl,
}:
let
  source = builtins.fromJSON (builtins.readFile ./source.json);
  inherit (stdenvNoCC.hostPlatform) system;
  # Official release target for each supported Nix system.
  targets = {
    x86_64-linux = "x86_64-unknown-linux-musl";
    aarch64-linux = "aarch64-unknown-linux-musl";
    aarch64-darwin = "aarch64-apple-darwin";
  };
in
stdenvNoCC.mkDerivation {
  pname = "codex";
  inherit (source) version;

  src = fetchurl {
    url = "https://github.com/openai/codex/releases/download/rust-v${source.version}/codex-package-${
      targets.${system} or (throw "codex-binary: unsupported system ${system}")
    }.tar.gz";
    hash = source.hashes.${system};
  };

  dontUnpack = true;
  dontBuild = true;
  # Preserve the official package layout and its bundled executables/libraries.
  dontFixup = true;
  installPhase = ''
    runHook preInstall
    mkdir -p "$out"
    tar -xzf "$src" -C "$out"
    test -x "$out/bin/codex"
    test -x "$out/bin/codex-code-mode-host"
    test -f "$out/codex-package.json"
    test -x "$out/codex-path/rg"
  ''
  # The sandbox helper only ships in the Linux package.
  + lib.optionalString stdenvNoCC.hostPlatform.isLinux ''
    test -x "$out/codex-resources/bwrap"
  ''
  + ''
    runHook postInstall
  '';

  meta = {
    description = "OpenAI Codex CLI, packaged from the official release";
    homepage = "https://github.com/openai/codex";
    license = lib.licenses.asl20;
    mainProgram = "codex";
    platforms = builtins.attrNames targets;
    sourceProvenance = [ lib.sourceTypes.binaryNativeCode ];
  };
}
