{
  description = "proxy-router Rust CLI and GPUI tray";

  inputs.nixpkgs.url = "https://channels.nixos.org/nixpkgs-unstable/nixexprs.tar.zst";

  outputs =
    { self, nixpkgs }:
    let
      inherit (nixpkgs) lib;
      forSystems = lib.genAttrs [
        "x86_64-linux"
        "aarch64-linux"
      ];
    in
    {
      packages = forSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          default = self.packages.${system}.proxy-router;
          proxy-router = pkgs.callPackage ./rust/package.nix { };
        }
      );

      apps = forSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
          launcher = name: setup: {
            type = "app";
            meta.description = "Run the Rust proxy-router tray or CLI";
            program = toString (
              pkgs.writeShellScript name ''
                set -eu
                if [ "$#" -eq 0 ]; then set -- tray; fi
                ${setup}
              ''
            );
          };
        in
        {
          default = launcher "proxy-router" ''
            exec ${lib.getExe self.packages.${system}.proxy-router} "$@"
          '';
          dev = launcher "proxy-router-dev" ''
            export CARGO_PROFILE_DEV_DEBUG=0
            export CARGO_TARGET_DIR="$PWD/rust/target"
            ./rust/dev.sh build --quiet --locked --workspace \
              --config 'profile.dev.opt-level=0' --config 'profile.dev.package."*".opt-level=0'
            exec "$CARGO_TARGET_DIR/debug/proxy-router" "$@"
          '';
        }
      );

      checks = forSystems (system: {
        inherit (self.packages.${system}) proxy-router;
      });

      devShells = forSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          default = pkgs.mkShell {
            inputsFrom = [ self.packages.${system}.proxy-router ];
            packages = with pkgs; [
              rust-analyzer
              rustfmt
              clippy
            ];
            LD_LIBRARY_PATH = lib.makeLibraryPath [
              pkgs.vulkan-loader
              pkgs.wayland
            ];
          };
        }
      );
    };
}
