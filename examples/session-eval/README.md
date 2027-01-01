# Recover a corrected requirement

The same model and two-file fixture run once under Pi and once under Quaver. Each trial gets a fresh world. The second prompt corrects the output key. The last prompt depends on that correction surviving a second compaction and a reopen. The host checks both files independently of the model's claims. Its exact comparison intentionally rejects alternative formatting.

## Offline check from the repository root

Use Node 24, Go and a Pi 1.12.0 executable. With an existing Pi executable, set `LEGATO_TEST_PI` to its absolute path and skip the installation.

```sh
fixture=$(mktemp -d)
npm install --prefix "$fixture" --ignore-scripts --no-fund --no-audit @earendil-works/pi-coding-agent@1.12.0
export LEGATO_TEST_PI="$fixture/node_modules/.bin/pi"
GOMAXPROCS=4 go test -p 3 ./internal/service -run 'TestControlledPureTrial|TestPureTrialOfflineRPC' -count=1 -v
```

The opt-in test uses real Pi RPC, a loopback scripted provider and two real writes. It uses the pure scheduler, a test spawner and fixture folders, bypassing tmux, the sandbox, the broker and the MCP catalog. The provider copies known answers when the correction survives. This checks plumbing and retention only. No model is loaded. The test runs serial pairs for 262144, 131072 and 32768 tokens. Remove the temporary installation afterwards.

## Run the example in an isolated Legato

1. Use a scratch Legato with sandbox and broker enabled, a disposable Pi agent directory and a local provider named `local` with model `coder` in that directory's `models.json`. Alternatively change both `model` fields to the same configured local model. Configure the real input capacity and maximum output. Give both variants identical tools. See [scratch setup](../../docs/agents/scratch-instance.md).
2. In the **disposable** Pi directory only, use `{"compaction":{"keepRecentTokens":1}}` in `settings.json`. Pi decides whether there is enough history before calling extensions. This small fixture needs a short retained tail to exercise both compactions. Do not change a live installation.
3. Copy `retention.eval.yaml` and its adjacent `fixture/` into the scratch configuration's `evals/` folder. Run the following commands against that scratch instance. The second command starts actual model work.

```sh
legato eval validate retention
legato eval run retention
```

4. Open Evals → retention and compare the rows. Run `legato eval trace <run-id> --json` for each workflow run. Only one cell of this eval runs at a time. Wait for the pair to finish before changing the shared YAML window to 131072 or the experimental 32768 and repeating. The default target is 262144. A model with a smaller declared capacity or insufficient output room cannot run that setting. Omit the field for the full runtime window.
5. To reverse cache order, swap the variant order and keep the YAML anchor on the first entry. Use separate runs and record order. Provider caches can persist across trials.

The host records a first match after a tool result and checks final equality again. A failing result stays visible even if the model reports success. The test includes a separate regression case for a correct intermediate state followed by a wrong edit. Timings from the longer direct RPC fixture in [Pi notes](../../docs/ai/pi-native.md) are separate from these evals.
