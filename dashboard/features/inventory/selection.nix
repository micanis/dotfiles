{ lib, root, cleanPath }:
let
  localFile = file: lib.hasPrefix root (toString file);
  evidenceFor = option: definitions:
    map (definition: { inherit option; file = cleanPath definition.file; })
      (builtins.filter (definition: localFile definition.file) definitions);
  # Walk option declarations, never arbitrary configuration values. Only force
  # a module's package after finding a local, effective enable = true.
  enabledChoices = path: options: config:
    if !builtins.isAttrs options || lib.isOption options then [] else
    let
      enable = options.enable or null;
      explicit = lib.isOption enable && builtins.any
        (definition: localFile definition.file && definition.value == true)
        enable.definitionsWithLocations;
      evidence = if explicit then evidenceFor (lib.concatStringsSep "." (path ++ [ "enable" ])) enable.definitionsWithLocations else [];
      candidates = if explicit && (config.enable or false) then
        builtins.filter lib.isDerivation [
          (config.package or null)
          (config.finalPackage or null)
          (config.dbusPackage or null)
        ] else [];
    in map (package: { inherit package evidence; }) candidates
      ++ lib.concatMap (name: enabledChoices (path ++ [ name ]) options.${name} (config.${name} or {}))
        (builtins.attrNames options);
in {
  captureModule = { lib, options, ... }: {
    options.atlasInventoryOptions = lib.mkOption {
      type = lib.types.raw;
      internal = true;
      visible = false;
      readOnly = true;
    };
    config.atlasInventoryOptions = options;
  };

  forScope = { options, config, packageOption, packageOptionName }:
    let
      choices = lib.concatMap (name:
        enabledChoices [ name ] (options.${name} or {}) (config.${name} or {}))
        [ "programs" "services" "networking" ];
    in package:
      let
        definitions = builtins.filter (definition:
          builtins.any (candidate: lib.isDerivation candidate && candidate.drvPath == package.drvPath) definition.value)
          packageOption.definitionsWithLocations;
        direct = evidenceFor packageOptionName definitions;
        enabled = lib.concatMap (choice: choice.evidence)
          (builtins.filter (choice: choice.package.drvPath == package.drvPath) choices);
        evidence = lib.unique (direct ++ enabled);
      in {
        kind = if evidence != [] then "selected" else if definitions != [] then "automatic" else "unknown";
        reason = if direct != [] then "package-list" else if enabled != [] then "enabled-option" else "module-default";
        inherit evidence;
      };
}
