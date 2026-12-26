FROM node:22-alpine AS notes
COPY editor /src
RUN cd /src && npm ci --ignore-scripts --no-audit --no-fund && node build.mjs /out

FROM node:22-alpine
WORKDIR /app
COPY server.js notefiles.js notemore.js find.js ./
COPY public ./public
COPY --from=notes /out ./public/notes/vendor
COPY entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh
ENV NODE_ENV=production PORT=8080 DATA_DIR=/data PUID=99 PGID=100
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/entrypoint.sh"]
