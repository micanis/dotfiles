# Additions for Linux hosts with a desktop.
{ pkgs, ... }:
{
  home.packages = with pkgs; [
    ghostty
    wl-clipboard
    xclip
  ];

  # Non-NixOS: show Nix apps (Ghostty) in the desktop's launcher and give them
  # GPU drivers. Activation prints the one-time `sudo` command for the drivers.
  targets.genericLinux.enable = true;

  xdg.configFile."ghostty".source = ../../../config/ghostty;
}
