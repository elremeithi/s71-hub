# Flattener

The engine of the scanner in Documents: [Flattener](https://github.com/deveworld/flattener) by World,
Apache-2.0 (`LICENSE`), from its `web/src` at commit `5c40b4ad030fd428c809040ead30a5fa33389dbe`.

These files are as they came, but for two, which are RaidPilot's own and small: `previews.ts` (Flattener's
draws a picture of every step; RaidPilot shows none) and `models.ts` (only the type that `scanner.ts` asks for;
`../worker.ts` loads the models).

The models are Flattener's too, version 1.1.0, Apache-2.0: <https://huggingface.co/DevWorld/flattener>.
The Docker image gets them while it's built (`../models.txt` has their checksums).
