ARG BASE_IMAGE=alpine:3.23@sha256:ff7f0c727dd796aa36787bfcd9a64bf35a6ce72a73451b3359fde849b6703d63
FROM ${BASE_IMAGE}
COPY --chmod=0555 authova-router /usr/local/bin/authova-router
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/authova-router"]
