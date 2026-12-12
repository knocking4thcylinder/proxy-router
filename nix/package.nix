{
  lib,
  stdenv,
  buildGoModule,
  go,
  go_1_27 ? null,
  pkg-config,
  installShellFiles,
  patchelf,
  libglvnd,
  wayland,
  libxkbcommon,
  vulkan-loader,
  xorg ? { },
  libx11 ? xorg.libX11,
  libxcursor ? xorg.libXcursor,
  libxi ? xorg.libXi,
  libxrandr ? xorg.libXrandr,
  libxinerama ? xorg.libXinerama,
  libxxf86vm ? xorg.libXxf86vm,
  libxext ? xorg.libXext,
  libxrender ? xorg.libXrender,
  enableGui ? true,
  version ? "dev",
  channel ? "stable",
  vendorHash ? "sha256-8wCNd79+xKvVhqPCivxyECd5RMXEpboMXU171sBfh+8=",
}:

let
  goPkg =
    if lib.versionAtLeast go.version "1.27" then
      go
    else if go_1_27 != null then
      go_1_27
    else
      throw "proxy-router requires Go >= 1.27 (found ${go.version})";

  goModuleBuilder = buildGoModule.override { go = goPkg; };

  linuxGuiBuildInputs = [
    libglvnd
    wayland
    libxkbcommon
    libx11
    libxcursor
    libxi
    libxrandr
    libxinerama
    libxxf86vm
  ];

  # GLFW loads OpenGL/X11/Wayland/Vulkan libraries dynamically via dlopen.
  # Keep them in RPATH on the binary itself (rather than a shell wrapper) so
  # `proxy-router start` can still inspect and copy `os.Executable()`.
  linuxGuiRuntimeLibs = linuxGuiBuildInputs ++ [
    libxext
    libxrender
    vulkan-loader
  ];
in
goModuleBuilder {
  pname = "proxy-router";
  inherit version vendorHash;

  src = lib.fileset.toSource {
    root = ../.;
    fileset = lib.fileset.unions [
      ../go.mod
      ../go.sum
      ../main.go
      ../internal
      ../assets
      ../packaging
    ];
  };

  subPackages = [ "." ];

  env.CGO_ENABLED = if enableGui then "1" else "0";

  flags = [ "-buildvcs=false" ];

  ldflags = [
    "-s"
    "-w"
    "-X github.com/knocking4thcylinder/proxy-router/internal/cli.Version=${version}"
    "-X github.com/knocking4thcylinder/proxy-router/internal/cli.Channel=${channel}"
  ];

  nativeBuildInputs =
    [ installShellFiles ]
    ++ lib.optionals (enableGui && stdenv.hostPlatform.isLinux) [
      pkg-config
      patchelf
    ];

  buildInputs = lib.optionals (enableGui && stdenv.hostPlatform.isLinux) linuxGuiBuildInputs;

  preCheck = ''
    export HOME="$TMPDIR"
  '';

  postInstall = ''
    install -Dm644 assets/icon.svg "$out/share/icons/hicolor/scalable/apps/proxy-router.svg"
  ''
  + lib.optionalString stdenv.hostPlatform.isLinux ''
    install -Dm644 packaging/linux/io.github.knocking4thcylinder.proxy-router.policy \
      "$out/share/polkit-1/actions/io.github.knocking4thcylinder.proxy-router.policy"
  ''
  + lib.optionalString (stdenv.buildPlatform.canExecute stdenv.hostPlatform) ''
    export HOME="$TMPDIR"
    installShellCompletion --cmd proxy-router \
      --bash <("$out/bin/proxy-router" completion bash) \
      --fish <("$out/bin/proxy-router" completion fish) \
      --zsh <("$out/bin/proxy-router" completion zsh)
  '';

  postFixup = lib.optionalString (enableGui && stdenv.hostPlatform.isLinux) ''
    patchelf --add-rpath "${lib.makeLibraryPath linuxGuiRuntimeLibs}" "$out/bin/proxy-router"
  '';

  meta = {
    description = "Command-line proxy client with subscriptions and file-based routing (Xray-core)";
    homepage = "https://github.com/knocking4thcylinder/proxy-router";
    mainProgram = "proxy-router";
    platforms = lib.platforms.unix;
  };
}
