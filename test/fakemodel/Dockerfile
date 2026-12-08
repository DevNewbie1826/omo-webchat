FROM node:24-bookworm-slim

WORKDIR /srv/fakemodel
COPY test/fakemodel/fake-model.mjs ./fake-model.mjs

EXPOSE 18799
HEALTHCHECK --interval=2s --timeout=3s --retries=30 --start-period=2s CMD node -e "fetch('http://127.0.0.1:18799/__health').then(r => process.exit(r.ok ? 0 : 1)).catch(() => process.exit(1))"
CMD ["node", "/srv/fakemodel/fake-model.mjs", "18799", "0.0.0.0"]
