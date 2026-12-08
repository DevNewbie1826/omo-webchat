ARG OMO_IMAGE=t40-omo:task40-a3
FROM ${OMO_IMAGE}
COPY --from=probe /t40-connect-probe /usr/local/bin/t40-connect-probe
COPY fake-provider.mjs /usr/local/bin/t40-fake-provider.mjs
COPY rpc-probe.mjs /usr/local/bin/t40-rpc-probe.mjs
