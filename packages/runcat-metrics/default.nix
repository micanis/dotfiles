{ lib, buildGoModule }:
let
  root = ../../config/runcat;
in
buildGoModule {
  pname = "runcat-metrics";
  version = "0.1.0";

  # Only Go sources, so README edits do not change the store path written into settings.
  src = lib.fileset.toSource {
    inherit root;
    fileset = lib.fileset.fileFilter (file: file.hasExt "go" || file.name == "go.mod") root;
  };

  vendorHash = null;

  meta = {
    description = "RunCat Neo custom metrics for Claude Code and Codex";
    mainProgram = "runcat-metrics";
    platforms = lib.platforms.darwin;
  };
}
