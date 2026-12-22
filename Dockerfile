# Build. The exact patch tag lets Dependabot see a new Go patch as a version update.
FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ephemeractl ./cmd/ephemeractl

# Runtime — needs CA certs to call HTTPS GitHub API. Runs as root: GitHub
# requires it for Docker actions, else the step can't write $GITHUB_OUTPUT.
FROM gcr.io/distroless/static-debian13@sha256:4c2cd1dee442c9a99924a378c7c126fac8fef14771579ef567c3f2bdd7a5122a
COPY --from=build /out/ephemeractl /usr/local/bin/ephemeractl
ENTRYPOINT ["/usr/local/bin/ephemeractl"]
