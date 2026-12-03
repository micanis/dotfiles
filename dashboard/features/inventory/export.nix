{ repo }:
let
  flake = builtins.getFlake repo;
  lib = flake.inputs.nixpkgs.lib;
  root = toString flake.outPath + "/";
  selection = import ./selection.nix { inherit lib root cleanPath; };
  extend = system: system.extendModules {
    modules = [{ home-manager.sharedModules = [ selection.captureModule ]; }];
  };
  darwin = extend flake.darwinConfigurations.darwin;
  nixos = extend flake.nixosConfigurations.nixos;
  # Export only package metadata. Never serialize the full host configuration.
  cleanPath = file:
    let
      original = toString file;
      path = if builtins.pathExists (original + "/default.nix")
        then original + "/default.nix" else original;
    in if lib.hasPrefix root path then lib.removePrefix root path
    else "upstream/" + builtins.baseNameOf path;
  definitionsFor = options: packages: fallback:
    if options == null then [ fallback ]
    else lib.unique (map (definition: cleanPath definition.file)
      (builtins.filter (definition:
        builtins.any (p: lib.isDerivation p && p.drvPath == packages.drvPath) definition.value
      ) options.definitionsWithLocations));
  describe = profile: scope: options: classify: package:
    let
      system = profile.platform;
      agents = flake.inputs.llm-agents.packages.${system};
      external = builtins.filter (name: builtins.hasAttr name agents &&
        agents.${name}.drvPath == package.drvPath)
        [ "claude-code" "codex" "antigravity-cli" ];
      isPaseo = package.drvPath == flake.inputs.paseo.packages.${system}.default.drvPath;
      isCharla = package.drvPath == flake.inputs.charla.packages.${system}.default.drvPath;
      position = package.meta.position or "";
      isBinary = lib.hasPrefix (root + "packages/codex-binary/") position;
      provider = if isPaseo then "paseo" else if isCharla then "charla" else if external != [] then "llm-agents"
        else if isBinary then "official-binary"
        else if lib.hasPrefix root position then "local"
        else if lib.hasPrefix (toString flake.inputs.nixpkgs.outPath + "/") position then "nixpkgs"
        else if lib.hasPrefix (toString flake.inputs.home-manager.outPath + "/") position then "home-manager"
        else if lib.hasPrefix (toString flake.inputs.nix-darwin.outPath + "/") position then "nix-darwin"
        else "generated";
      origins = definitionsFor options package profile.entry;
      selected = classify package;
      selectedFiles = lib.unique (map (evidence: evidence.file) selected.evidence);
    in {
      name = lib.getName package;
      version = package.version or "";
      description = package.meta.description or "";
      inherit scope provider;
      manager = "Nix";
      storePath = toString package.outPath;
      selection = selected;
      entry = profile.entry;
      declarations = if selectedFiles != [] then selectedFiles else if origins == [] then [ profile.entry ] else origins;
      declarationKind = if options == null then "entry" else "definition";
    };
  profiles = [
    {
      id = "darwin"; label = "macOS"; subtitle = "nix-darwin + Home Manager";
      platform = "aarch64-darwin"; entry = "hosts/darwin/default.nix";
      home = darwin.config.home-manager.users.micanis;
      homeOptions = darwin.config.home-manager.users.micanis.atlasInventoryOptions; system = darwin;
    }
    {
      id = "linux-gui"; label = "Linux GUI"; subtitle = "Home Manager · Desktop";
      platform = "x86_64-linux"; entry = "hosts/linux-gui/home.nix";
      home = flake.homeConfigurations.linux-gui.config;
      homeOptions = flake.homeConfigurations.linux-gui.options;
      system = null;
    }
    {
      id = "linux-headless"; label = "Linux Headless"; subtitle = "Home Manager · Server";
      platform = "x86_64-linux"; entry = "hosts/linux-headless/home.nix";
      home = flake.homeConfigurations.linux-headless.config;
      homeOptions = flake.homeConfigurations.linux-headless.options;
      system = null;
    }
    {
      id = "nixos"; label = "NixOS"; subtitle = "NixOS + Home Manager";
      platform = "x86_64-linux"; entry = "hosts/nixos/configuration.nix";
      home = nixos.config.home-manager.users.micanis;
      homeOptions = nixos.config.home-manager.users.micanis.atlasInventoryOptions; system = nixos;
    }
  ];
in
map (profile: let
  homeSelection = selection.forScope {
    options = profile.homeOptions; config = profile.home;
    packageOption = profile.homeOptions.home.packages; packageOptionName = "home.packages";
  };
  systemSelection = if profile.system == null then null else selection.forScope {
    options = profile.system.options; config = profile.system.config;
    packageOption = profile.system.options.environment.systemPackages; packageOptionName = "environment.systemPackages";
  };
in {
  inherit (profile) id label subtitle platform entry;
  packages = map (describe profile "user" profile.homeOptions.home.packages homeSelection) profile.home.home.packages
    ++ lib.optionals (profile.system != null)
      (map (describe profile "system" profile.system.options.environment.systemPackages systemSelection)
        profile.system.config.environment.systemPackages)
    ++ lib.optionals (profile.id == "darwin") (
      map (cask: {
        name = if builtins.isString cask then cask else cask.name;
        version = ""; description = "Homebrew Cask";
        scope = "system"; provider = "homebrew"; manager = "Homebrew Cask";
        storePath = null;
        entry = profile.entry; declarations = [ "modules/darwin/apps.nix" ];
        declarationKind = "definition";
        selection = { kind = "selected"; reason = "package-list"; evidence = [{ option = "homebrew.casks"; file = "modules/darwin/apps.nix"; }]; };
      }) darwin.config.homebrew.casks
      ++ lib.mapAttrsToList (name: id: {
        inherit name; version = ""; description = "Mac App Store ID: ${toString id}";
        scope = "system"; provider = "app-store"; manager = "Mac App Store";
        storePath = null;
        entry = profile.entry; declarations = [ "modules/darwin/apps.nix" ];
        declarationKind = "definition";
        selection = { kind = "selected"; reason = "package-list"; evidence = [{ option = "homebrew.masApps"; file = "modules/darwin/apps.nix"; }]; };
      }) darwin.config.homebrew.masApps
    );
}) profiles
