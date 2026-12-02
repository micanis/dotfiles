{ lib, pkgs, ... }:
let
  runcatMetrics = pkgs.callPackage ../../../packages/runcat-metrics { };
in
{
  # Claude and Codex own these settings files, so merge our entries at activation.
  # The entries point at this store path; install rewrites them after each rebuild.
  home.activation.installRunCatMetrics = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
    $DRY_RUN_CMD ${lib.getExe runcatMetrics} install
  '';
}
