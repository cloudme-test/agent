# Cloud.me Test agent image. The build context is this directory plus the server
# build of the target architecture as ./cloudme-test-agent (mode 0755); the
# release pipeline builds once per architecture and combines the images into one
# multi-architecture manifest. Nothing in the final stage runs for the target
# platform (build hosts register no QEMU): the first stage runs on the build
# platform and only its output is copied.
#
#   docker run -d --restart=always --network host \
#     --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
#     -e TOKEN=XXX -v cmt-data:/data <image>
#   docker run --rm <image> --version
#
# The agent runs as uid/gid 377, not as root, with CAP_NET_RAW as its only
# capability (PING and traceroute need it): the binary carries it as a permitted
# file capability (cap_net_raw+p, set in the first stage). The container grants it
# only when NET_RAW is in its bounding set (--cap-add=NET_RAW, or Docker's default
# set); without it the binary still starts (--version works), without raw sockets.
# The agent makes it effective itself and keeps it as an ambient capability for
# the upgraded binaries it starts. /data belongs to 377 (mode 0755): a new named
# volume takes that owner and mode from the image; a host directory mounted there
# must be chown 377:377 and not writable by others.
#
# The binary in the image is only where the launcher starts: upgrades are
# downloaded into the /data volume (/data/bin), docker restarts the container
# after one, and the launcher runs the newest binary from the volume. They survive
# re-creating the container, so users never have to pull a new image.
#
# The first stage is pinned by the multi-architecture digest of
# deploy/images.lock (agent-image-certs; scripts/ci/base-digests.sh checks it).
#
# The context also holds the agent's LICENSE, NOTICE and THIRD_PARTY_NOTICES
# (docker-images.sh copies them from agent/): the licenses of the Go modules and
# of the certificates require their notices in the image. Changing the base or
# what is copied from it means regenerating THIRD_PARTY_NOTICES (tools/notices
# reads the Alpine release from the FROM line below, and allows exactly the COPY
# lines of the final stage). libcap-setcap of the first stage does not reach the
# image.
FROM --platform=$BUILDPLATFORM alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f AS certs
RUN apk add --no-cache ca-certificates libcap-setcap && mkdir -p /out/data
COPY cloudme-test-agent /out/cloudme-test-agent
RUN setcap cap_net_raw+p /out/cloudme-test-agent

FROM scratch
COPY --from=certs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=certs /out/cloudme-test-agent /usr/bin/cloudme-test-agent
COPY --from=certs --chown=377:377 /out/data/ /data/
COPY LICENSE NOTICE THIRD_PARTY_NOTICES /usr/share/doc/cloudme-test-agent/
ENV CMT_PLATFORM=docker
USER 377:377
VOLUME ["/data"]
ENTRYPOINT ["/usr/bin/cloudme-test-agent"]
CMD ["run", "--platform", "docker"]
