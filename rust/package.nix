{
  lib,
  rustPlatform,
  pkg-config,
  makeWrapper,
  fontconfig,
  freetype,
  libxkbcommon,
  libxcb,
  vulkan-loader,
  wayland,
  xray,
  python3,
}:
rustPlatform.buildRustPackage {
  pname = "proxy-router";
  version = (lib.importTOML ./Cargo.toml).workspace.package.version;
  src = lib.fileset.toSource {
    root = ./.;
    fileset = lib.fileset.unions [
      ./Cargo.toml
      ./Cargo.lock
      ./crates
    ];
  };
  cargoLock.lockFile = ./Cargo.lock;

  nativeBuildInputs = [
    pkg-config
    makeWrapper
  ];
  buildInputs = [
    fontconfig
    freetype
    libxkbcommon
    libxcb
  ];
  nativeCheckInputs = [ python3 ];

  # Keep the first build short for the GPUI workspace.
  env.CARGO_PROFILE_RELEASE_OPT_LEVEL = "1";
  postInstall = ''
    ln -s ${lib.getExe xray} "$out/bin/xray"
    wrapProgram "$out/bin/proxy-router-gui" \
      --suffix LD_LIBRARY_PATH : ${
        lib.makeLibraryPath [
          vulkan-loader
          wayland
        ]
      }
  '';

  meta = {
    mainProgram = "proxy-router";
    platforms = lib.platforms.linux;
    license = lib.licenses.mit;
  };
}
