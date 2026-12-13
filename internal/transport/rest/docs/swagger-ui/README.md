# Swagger UI assets

The files come from [swagger-ui-dist 5.36.0](https://www.npmjs.com/package/swagger-ui-dist/v/5.36.0). The npm archive has the following integrity value.

```text
sha512-Lt6/Kb0gXmLdiabLhvso4VdJP9V7qJWB0zh0gzeXUV3+CMOTzMmvpJRSXN7EAjfwixwmoi9ezDbLHiexC7lA9A==
```

[docs.go](../../docs.go) embeds the two gzip files and the license notices. Building and running Linkforge requires no npm installation or CDN access.

To update the assets, download the pinned release with `npm pack swagger-ui-dist@5.36.0 --ignore-scripts` in a temporary directory, verify the archive and extract it. For a new release, update the version and archive integrity here. From this directory, set `src` to the extracted `package` directory and run the following commands.

```sh
gzip -9n -c "$src/swagger-ui-bundle.js" > swagger-ui-bundle.js.gz
gzip -9n -c "$src/swagger-ui.css" > swagger-ui.css.gz
cp "$src/LICENSE" "$src/NOTICE" .
cp "$src/swagger-ui-bundle.js.LICENSE.txt" swagger-ui-bundle.js.LICENSE
```

The server exposes the bundle license at the original `swagger-ui-bundle.js.LICENSE.txt` URL. Run `go test ./internal/transport/rest` from the repository root and check the [browser walkthrough](../../../../../README.md#swagger-ui) after upgrading.
