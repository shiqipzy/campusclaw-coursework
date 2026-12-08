FROM node:24-alpine AS build
WORKDIR /app
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --ignore-scripts
COPY frontend/classroom.jsx frontend/classroom.css ./
RUN npm run build

FROM nginx:1.27-alpine
ARG APP_REVISION=local
LABEL org.opencontainers.image.revision=$APP_REVISION
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY web/ /usr/share/nginx/html/
COPY frontend/classroom.html /usr/share/nginx/html/
COPY --from=build /app/dist/ /usr/share/nginx/html/classroom-assets/
