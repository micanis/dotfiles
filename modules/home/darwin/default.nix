# User environment for macOS.
{ pkgs, inputs, ... }:
let
  llmAgents = inputs.llm-agents.packages.${pkgs.stdenv.hostPlatform.system};
in
{
  imports = [
    ./default-apps.nix
    ./karabiner.nix
    ./runcat.nix
    ./vivaldi.nix
  ];

  home.packages = [
    pkgs.ffmpeg
    llmAgents.claude-code
    # Official prebuilt Codex, as on Linux, to avoid a Rust source build.
    (pkgs.callPackage ../../../packages/codex-binary { })
    llmAgents.antigravity-cli
  ];

  # Ghostty itself is installed as a Homebrew cask (modules/darwin/apps.nix).
  xdg.configFile."ghostty".source = ../../../config/ghostty;
}
