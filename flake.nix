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
          mkProxyRouter =
            panel:
            pkgs.buildGoModule {
              pname = "proxy-router";
              version = "unstable-${builtins.substring 0 8 self.lastModifiedDate}";
              src = lib.fileset.toSource {
                root = ./.;
                fileset = lib.fileset.unions [
                  ./go.mod
                  ./go.sum
                  ./main.go
                  ./internal
                ];
              };
              vendorHash = "sha256-76eNsqbBpOXomVKFjJZinIIGgS/7EkxEgpM3Z/LLWLE=";
              tags = lib.optionals panel ([ "panel" ] ++ lib.optional pkgs.stdenv.hostPlatform.isLinux "x11");
              nativeBuildInputs = [ pkgs.installShellFiles ] ++ lib.optional panel pkgs.pkg-config;
              buildInputs = lib.optionals (panel && pkgs.stdenv.hostPlatform.isLinux) (
                with pkgs;
                [
                  libGL
                  libx11
                  libxcursor
                  libxi
                  libxinerama
                  libxrandr
                  libxxf86vm
                ]
              );
              ldflags = [
                "-s"
                "-w"
              ];

              # Reuse the compiled Xray dependencies when running the tests.
              checkFlags = [ "-trimpath" ];
              preCheck = ''
                export HOME="$TMPDIR"
                # Linux user namespaces can map the owner of / to nobody.
                # secpath.TestCheck requires a root-owned ancestor chain.
                if [[ $(stat -c %u /) == 65534 ]]; then
                  checkFlags+=' -skip=^TestCheck$'
                fi
              '';

              postInstall = ''
                installShellCompletion --cmd proxy-router \
                  --bash <($out/bin/proxy-router completion bash) \
                  --fish <($out/bin/proxy-router completion fish) \
                  --zsh <($out/bin/proxy-router completion zsh)
              '';

              meta.mainProgram = "proxy-router";
            };
        in
        {
          default = self.packages.${system}.proxy-router;
          proxy-router = pkgs.callPackage ./rust/package.nix { };
          proxy-router-go = mkProxyRouter false;
          proxy-router-go-panel = mkProxyRouter true;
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
