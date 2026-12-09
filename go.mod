module github.com/databricks/cli

go 1.27.0

toolchain go1.27.5

require (
	charm.land/bubbles/v2 v2.2.1 // MIT
	charm.land/bubbletea/v2 v2.1.1 // MIT
	charm.land/huh/v2 v2.0.3 // MIT
	charm.land/lipgloss/v2 v2.1.0 // MIT
	dario.cat/mergo v1.0.2 // BSD-3-Clause
	github.com/BurntSushi/toml v1.6.0 // MIT
	github.com/Masterminds/semver/v3 v3.5.0 // MIT
	github.com/charmbracelet/colorprofile v0.4.3 // MIT
	github.com/charmbracelet/x/ansi v0.11.10 // MIT
	github.com/containerd/errdefs v1.0.0 // Apache-2.0
	github.com/databricks/databricks-sdk-go v0.208.0 // Apache-2.0
	github.com/databricks/sdk-go/auth v0.3.0 // Apache-2.0
	github.com/databricks/sdk-go/clusterpolicies v0.13.0 // Apache-2.0
	github.com/databricks/sdk-go/core v0.2.0 // Apache-2.0
	github.com/databricks/sdk-go/files v0.12.0 // Apache-2.0
	github.com/databricks/sdk-go/options v0.4.0 // Apache-2.0
	github.com/databricks/sdk-go/postgres v0.18.0 // Apache-2.0
	github.com/google/go-containerregistry v0.22.1 // Apache-2.0
	github.com/google/jsonschema-go v0.4.3 // MIT
	github.com/gorilla/websocket v1.5.4-0.20240701034025-d67f41855da4 // BSD-2-Clause
	github.com/hexops/gotextdiff v1.0.3 // BSD-3-Clause
	github.com/jackc/pgx/v5 v5.13.0 // MIT
	github.com/klauspost/pgzip v1.3.0 // MIT
	github.com/mattn/go-isatty v0.0.24 // MIT
	github.com/moby/moby/client v0.5.1 // Apache-2.0
	github.com/muesli/termenv v0.16.0 // MIT
	github.com/pkg/browser v0.0.0-20240102092130-5ac0b6a4141c // BSD-2-Clause
	github.com/quasilyte/go-ruleguard/dsl v0.3.22 // BSD-3-Clause
	github.com/sabhiram/go-gitignore v0.0.0-20210923224102-525f6e181f06 // MIT
	github.com/spf13/cobra v1.10.2 // Apache-2.0
	github.com/spf13/pflag v1.1.0 // BSD-3-Clause
	github.com/stretchr/testify v1.12.1 // MIT
	github.com/tailscale/hujson v0.0.0-20250605163823-992244df8c5a // BSD-3-Clause
	github.com/zalando/go-keyring v0.2.8 // MIT
	go.yaml.in/yaml/v4 v4.0.0 // MIT AND Apache-2.0
	golang.org/x/crypto v0.59.0 // BSD-3-Clause
	golang.org/x/image v0.48.0 // BSD-3-Clause
	golang.org/x/mod v0.43.0 // BSD-3-Clause
	golang.org/x/net v0.63.0 // BSD-3-Clause
	golang.org/x/oauth2 v0.38.0 // BSD-3-Clause
	golang.org/x/sync v0.25.0 // BSD-3-Clause
	golang.org/x/sys v0.50.0 // BSD-3-Clause
	golang.org/x/term v0.48.0 // BSD-3-Clause
	golang.org/x/text v0.44.0 // BSD-3-Clause
	google.golang.org/grpc v1.83.2 // Apache-2.0
	google.golang.org/protobuf v1.36.12 // BSD-3-Clause
	gopkg.in/ini.v1 v1.68.0 // Apache-2.0
)

require (
	cloud.google.com/go/auth v0.18.2 // indirect
	cloud.google.com/go/auth/oauth2adapt v0.2.8 // indirect
	cloud.google.com/go/compute/metadata v0.9.0 // indirect
	github.com/Microsoft/go-winio v0.6.2 // indirect
	github.com/atotto/clipboard v0.1.4 // indirect
	github.com/aymanbagabas/go-osc52/v2 v2.0.1 // indirect
	github.com/catppuccin/go v0.3.0 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/charmbracelet/ultraviolet v0.0.0-20261008173134-6b8d4baf91b4 // indirect
	github.com/charmbracelet/x/exp/ordered v0.1.0 // indirect
	github.com/charmbracelet/x/exp/strings v0.0.0-20240722160745-212f7b056ed0 // indirect
	github.com/charmbracelet/x/term v0.2.2 // indirect
	github.com/charmbracelet/x/termios v0.1.1 // indirect
	github.com/charmbracelet/x/windows v0.2.2 // indirect
	github.com/clipperhouse/displaywidth v0.11.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/containerd/errdefs/pkg v0.3.0 // indirect
	github.com/danieljoos/wincred v1.2.3 // indirect
	github.com/distribution/reference v0.6.0 // indirect
	github.com/docker/cli v29.7.2+incompatible // indirect
	github.com/docker/docker-credential-helpers v0.9.3 // indirect
	github.com/docker/go-connections v0.7.0 // indirect
	github.com/docker/go-units v0.5.0 // indirect
	github.com/dustin/go-humanize v1.0.1 // indirect
	github.com/felixge/httpsnoop v1.0.4 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	github.com/google/go-querystring v1.2.0 // indirect
	github.com/google/s2a-go v0.1.9 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/googleapis/enterprise-certificate-proxy v0.3.11 // indirect
	github.com/googleapis/gax-go/v2 v2.17.0 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/klauspost/compress v1.20.3 // indirect
	github.com/lucasb-eyer/go-colorful v1.4.1 // indirect
	github.com/mattn/go-runewidth v0.0.31 // indirect
	github.com/mitchellh/hashstructure/v2 v2.0.2 // indirect
	github.com/moby/docker-image-spec v1.3.1 // indirect
	github.com/moby/moby/api v1.55.0 // indirect
	github.com/muesli/cancelreader v0.2.2 // indirect
	github.com/opencontainers/go-digest v1.0.0 // indirect
	github.com/opencontainers/image-spec v1.1.1 // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	github.com/sirupsen/logrus v1.9.4 // indirect
	github.com/stretchr/objx v0.5.3 // indirect
	github.com/xo/terminfo v1.0.0 // indirect
	go.opentelemetry.io/auto/sdk v1.2.1 // indirect
	go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp v0.68.0 // indirect
	go.opentelemetry.io/otel v1.47.0 // indirect
	go.opentelemetry.io/otel/log v1.47.0 // indirect
	go.opentelemetry.io/otel/metric v1.47.0 // indirect
	go.opentelemetry.io/otel/trace v1.47.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/exp v0.0.0-20240222234643-814bf88cf225 // indirect
	golang.org/x/time v0.14.0 // indirect
	google.golang.org/api v0.265.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260526163538-3dc84a4a5aaa // indirect
)
