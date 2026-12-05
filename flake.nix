{
  description = "micanis dotfiles";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

    home-manager = {
      url = "github:nix-community/home-manager/master";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    nix-darwin = {
      url = "github:nix-darwin/nix-darwin/master";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    # AI coding agents (Claude Code, Codex, Antigravity CLI) packaged outside nixpkgs.
    llm-agents.url = "git+https://github.com/numtide/llm-agents.nix.git?shallow=1";

    # Keep Paseo's own nixpkgs pin: its npm dependency hash depends on it.
    paseo.url = "github:getpaseo/paseo";

    # Released charla; bump the tag here for a new release. Its vendorHash
    # depends on its own nixpkgs pin, like Paseo.
    charla.url = "github:micanis/charla/v0.1.0";
  };

  outputs =
    inputs@{
      nixpkgs,
      home-manager,
      nix-darwin,
      ...
    }:
    let
      username = "micanis";
      homeStateVersion = "25.05";

      # Extra arguments available to every module, both system-level
      # (nix-darwin / NixOS) and Home Manager.
      argsFor = homeDirectory: {
        inherit
          inputs
          username
          homeStateVersion
          homeDirectory
          ;
      };
      darwinArgs = argsFor "/Users/${username}";
      linuxArgs = argsFor "/home/${username}";

      # Standalone Linux follows the invoking user when evaluated with --impure.
      # Keep the fixed identity above for nix-darwin and NixOS.
      standaloneUsername = builtins.getEnv "USER";
      standaloneHome = builtins.getEnv "HOME";
      standaloneLinuxArgs = linuxArgs // {
        username = if standaloneUsername != "" then standaloneUsername else username;
        homeDirectory = if standaloneHome != "" then standaloneHome else linuxArgs.homeDirectory;
      };

      pkgsFor =
        system:
        import nixpkgs {
          inherit system;
          config.allowUnfree = true;
        };

      # Standalone Linux also follows the machine's architecture (e.g. aarch64
      # on a Jetson). Pure evaluation, or evaluation on macOS, gets x86_64.
      currentSystem = builtins.currentSystem or "";
      standaloneSystem =
        if nixpkgs.lib.hasSuffix "-linux" currentSystem then currentSystem else "x86_64-linux";

      # Standalone Home Manager for non-NixOS Linux.
      mkHome =
        hostModule:
        home-manager.lib.homeManagerConfiguration {
          pkgs = pkgsFor standaloneSystem;
          extraSpecialArgs = standaloneLinuxArgs;
          modules = [ hostModule ];
        };

      forAllSystems = nixpkgs.lib.genAttrs [
        "aarch64-darwin"
        "x86_64-linux"
      ];
    in
    {
      darwinConfigurations.darwin = nix-darwin.lib.darwinSystem {
        system = "aarch64-darwin";
        specialArgs = darwinArgs;
        modules = [
          ./hosts/darwin
          home-manager.darwinModules.home-manager
        ];
      };

      homeConfigurations = {
        linux-gui = mkHome ./hosts/linux-gui/home.nix;
        linux-headless = mkHome ./hosts/linux-headless/home.nix;

        # Empty generation used by bootstrap/uninstall.sh. Activating it
        # removes every file and package the profiles above installed.
        linux-uninstall = mkHome (
          { username, homeDirectory, ... }:
          {
            uninstall = true;
            home.username = username;
            home.homeDirectory = homeDirectory;
          }
        );
      };

      nixosConfigurations.nixos = nixpkgs.lib.nixosSystem {
        system = "x86_64-linux";
        specialArgs = linuxArgs;
        modules = [
          ./hosts/nixos/configuration.nix
          home-manager.nixosModules.home-manager
        ];
      };

      # `nix develop` gives the tools used to edit and lint this repository.
      devShells = forAllSystems (
        system:
        let
          pkgs = pkgsFor system;
        in
        {
          default = pkgs.mkShell {
            packages = with pkgs; [
              git
              nixfmt
              nil
              statix
              deadnix
            ];
          };
        }
      );
    };
}
