module github.com/databricks/cli

go 1.27.0

toolchain go1.27.5

require (
	charm.land/bubbles/v2 v2.2.2 // MIT
	charm.land/bubbletea/v2 v2.2.0 // MIT
	charm.land/huh/v2 v2.0.3 // MIT
	charm.land/lipgloss/v2 v2.1.1 // MIT
	dario.cat/mergo v1.0.2 // BSD-3-Clause
	github.com/BurntSushi/toml v1.6.0 // MIT
	github.com/Masterminds/semver/v3 v3.5.0 // MIT
	github.com/charmbracelet/colorprofile v0.4.3 // MIT
	github.com/charmbracelet/ultraviolet v0.0.0-20261008173134-6b8d4baf91b4 // MIT
	github.com/charmbracelet/x/ansi v0.12.0 // MIT
	github.com/charmbracelet/x/vt v0.1.1 // MIT
	github.com/databricks/databricks-sdk-go v0.215.0 // Apache-2.0
	github.com/databricks/sdk-go/accessmanagement v0.15.0 // Apache-2.0
	github.com/databricks/sdk-go/aifunctions v0.19.0 // Apache-2.0
	github.com/databricks/sdk-go/auth v0.7.0 // Apache-2.0
	github.com/databricks/sdk-go/authentication v0.12.0 // Apache-2.0
	github.com/databricks/sdk-go/cleanrooms v0.15.0 // Apache-2.0
	github.com/databricks/sdk-go/clusterpolicies v0.17.0 // Apache-2.0
	github.com/databricks/sdk-go/clusters v0.16.0 // Apache-2.0
	github.com/databricks/sdk-go/computemigrations v0.9.0 // Apache-2.0
	github.com/databricks/sdk-go/core v0.6.0 // Apache-2.0
	github.com/databricks/sdk-go/customllms v0.11.0 // Apache-2.0
	github.com/databricks/sdk-go/files v0.18.0 // Apache-2.0
	github.com/databricks/sdk-go/jobs v0.28.0 // Apache-2.0
	github.com/databricks/sdk-go/lakeview v0.14.0 // Apache-2.0
	github.com/databricks/sdk-go/marketplaces v0.13.0 // Apache-2.0
	github.com/databricks/sdk-go/modelregistry v0.12.0 // Apache-2.0
	github.com/databricks/sdk-go/networking v0.18.0 // Apache-2.0
	github.com/databricks/sdk-go/notificationdestinations v0.13.0 // Apache-2.0
	github.com/databricks/sdk-go/oauth v0.15.0 // Apache-2.0
	github.com/databricks/sdk-go/options v0.8.0 // Apache-2.0
	github.com/databricks/sdk-go/pipelines v0.24.0 // Apache-2.0
	github.com/databricks/sdk-go/policyfamilies v0.11.0 // Apache-2.0
	github.com/databricks/sdk-go/postgres v0.23.0 // Apache-2.0
	github.com/databricks/sdk-go/scim v0.12.0 // Apache-2.0
	github.com/databricks/sdk-go/settings v0.14.0 // Apache-2.0
	github.com/databricks/sdk-go/sharing v0.17.0 // Apache-2.0
	github.com/databricks/sdk-go/statementexecution v0.15.0 // Apache-2.0
	github.com/databricks/sdk-go/uc/artifactallowlists v0.11.0 // Apache-2.0
	github.com/databricks/sdk-go/uc/credentials v0.14.0 // Apache-2.0
	github.com/databricks/sdk-go/uc/metastores v0.12.0 // Apache-2.0
	github.com/databricks/sdk-go/uc/resourcequotas v0.12.0 // Apache-2.0
	github.com/databricks/sdk-go/usagedashboards v0.12.0 // Apache-2.0
	github.com/google/jsonschema-go v0.4.4 // MIT
	github.com/gorilla/websocket v1.5.4-0.20240701034025-d67f41855da4 // BSD-2-Clause
	github.com/hexops/gotextdiff v1.0.3 // BSD-3-Clause
	github.com/jackc/pgx/v5 v5.13.0 // MIT
	github.com/klauspost/pgzip v1.3.0 // MIT
	github.com/mattn/go-isatty v0.0.24 // MIT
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
	golang.org/x/crypto v0.60.0 // BSD-3-Clause
	golang.org/x/image v0.48.0 // BSD-3-Clause
	golang.org/x/mod v0.43.0 // BSD-3-Clause
	golang.org/x/net v0.64.0 // BSD-3-Clause
	golang.org/x/oauth2 v0.38.0 // BSD-3-Clause
	golang.org/x/sync v0.25.0 // BSD-3-Clause
	golang.org/x/sys v0.51.0 // BSD-3-Clause
	golang.org/x/term v0.48.0 // BSD-3-Clause
	golang.org/x/text v0.44.0 // BSD-3-Clause
	google.golang.org/grpc v1.84.1 // Apache-2.0
	google.golang.org/protobuf v1.36.12 // BSD-3-Clause
	gopkg.in/ini.v1 v1.68.0 // Apache-2.0
)

require (
	cloud.google.com/go/auth v0.20.0 // indirect
	cloud.google.com/go/auth/oauth2adapt v0.2.8 // indirect
	cloud.google.com/go/compute/metadata v0.9.0 // indirect
	github.com/atotto/clipboard v0.1.4 // indirect
	github.com/aymanbagabas/go-osc52/v2 v2.0.1 // indirect
	github.com/catppuccin/go v0.3.0 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/charmbracelet/x/exp/ordered v0.1.0 // indirect
	github.com/charmbracelet/x/exp/strings v0.0.0-20240722160745-212f7b056ed0 // indirect
	github.com/charmbracelet/x/term v0.2.2 // indirect
	github.com/charmbracelet/x/termios v0.1.1 // indirect
	github.com/charmbracelet/x/windows v0.2.2 // indirect
	github.com/clipperhouse/displaywidth v0.11.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/danieljoos/wincred v1.2.3 // indirect
	github.com/dustin/go-humanize v1.1.0 // indirect
	github.com/felixge/httpsnoop v1.1.0 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	github.com/google/go-querystring v1.2.0 // indirect
	github.com/google/s2a-go v0.1.9 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/googleapis/enterprise-certificate-proxy v0.3.15 // indirect
	github.com/googleapis/gax-go/v2 v2.22.0 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/klauspost/compress v1.20.3 // indirect
	github.com/lucasb-eyer/go-colorful v1.4.1 // indirect
	github.com/mattn/go-runewidth v0.0.31 // indirect
	github.com/mitchellh/hashstructure/v2 v2.0.2 // indirect
	github.com/muesli/cancelreader v0.2.2 // indirect
	github.com/rivo/uniseg v0.4.8-0.20261110175422-3a370411ca06 // indirect
	github.com/stretchr/objx v0.5.3 // indirect
	github.com/xo/terminfo v1.0.0 // indirect
	go.opentelemetry.io/auto/sdk v1.2.1 // indirect
	go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp v0.69.0 // indirect
	go.opentelemetry.io/otel v1.47.0 // indirect
	go.opentelemetry.io/otel/log v1.47.0 // indirect
	go.opentelemetry.io/otel/metric v1.47.0 // indirect
	go.opentelemetry.io/otel/trace v1.47.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/time v0.15.0 // indirect
	google.golang.org/api v0.278.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260706201446-f0a921348800 // indirect
)
