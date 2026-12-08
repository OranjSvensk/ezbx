# Throwaway probe image for the isolation test. Not part of a box.
#
# Build from the repository root:
#   docker build -f docker/probe.Dockerfile -t ezbx-probe:dev .

ARG GO_IMAGE=golang:1.27.4@sha256:205c7636d74e0ffbe3d007162df7d74f859f5a8c8322dfb9f907977686c126cf

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
# Fetch the modules listed in go.sum first; their hashes are checked. Behind
# a proxy with its own certificate authority, pass it as a build secret:
#   --secret id=ezbx_extra_ca,src=/path/to/proxy-ca.pem (see docs/build.md)
RUN --mount=type=secret,id=ezbx_extra_ca \
    if [ -s /run/secrets/ezbx_extra_ca ]; then \
      cat /etc/ssl/certs/ca-certificates.crt /run/secrets/ezbx_extra_ca > /tmp/ezbx-ca.pem \
      && export SSL_CERT_FILE=/tmp/ezbx-ca.pem; \
    fi \
 && go mod download \
 && rm -f /tmp/ezbx-ca.pem
COPY tools ./tools
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -buildid=" -o /out/isoprobe ./tools/isoprobe

FROM scratch
COPY --from=build /out/isoprobe /isoprobe
USER 65532:65532
LABEL ezbx.managed="true"
ENTRYPOINT ["/isoprobe"]
