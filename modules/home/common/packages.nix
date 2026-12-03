{ pkgs, inputs, ... }:
{
  home.packages = with pkgs; [
    devbox
    zellij
    helix
    ripgrep
    fd
    bat
    eza
    fzf
    yazi
    lazygit
    dust
    procs
    hyperfine
    tokei
    jq
    yq-go
    inputs.paseo.packages.${pkgs.stdenv.hostPlatform.system}.default
    inputs.charla.packages.${pkgs.stdenv.hostPlatform.system}.default
  ];
}
