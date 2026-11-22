# Home Keep web client

The React and TypeScript SPA calls the same-origin `/api/v1` backend and provides a workspace switcher. Vite builds modern bundles and SystemJS bundles targeting iOS and Safari 9. The Docker build compiles the SPA in its Node stage and embeds `dist` in the Go server. See the [architecture](../docs/ARCHITECTURE.md) for workspace selection and API contracts.
