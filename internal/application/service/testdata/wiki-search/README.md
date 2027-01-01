# Wiki search retrieval fixture

The corpus contains 16 Chinese handbook pages and 24 labeled queries. Each query has one target. The set covers paraphrases, exact titles and identifiers, including overlapping topics such as password updates and authenticator resets.

The ordinary `TestWikiHybridRetrievalQuality` test replays vector candidates and runs the Wiki tool against an in-memory SQLite page repository. It needs no model or network. The live test also runs the production document vector index, knowledge-base search and page lookup. Only the embedding service is replaced by recorded outputs from the actual model.

To regenerate the candidates and run the live check from the repository root, use a Python environment with `numpy`, `onnxruntime`, `tokenizers` and `sqlite-vec==0.1.6`. Use the quantized ONNX model and tokenizer from [Xenova/bge-small-zh-v1.5 at 75c43b0](https://huggingface.co/Xenova/bge-small-zh-v1.5/tree/75c43b069aac4d136ba6bc1122f995fedcfd2781). Put `onnx/model_quantized.onnx` and `tokenizer.json` in the same local directory.

```sh
fixture=internal/application/service/testdata/wiki-search
python "$fixture/encode.py" "$MODEL_DIR" --vectors "$VECTORS_FILE"
WEKNORA_WIKI_EVAL_VECTORS="$VECTORS_FILE" go test -tags sqlite_fts5 -count=1 -v "./$fixture/live"
```

Set `VECTORS_FILE` to an absolute output path. The Go test uses the project’s usual C compiler and SQLite development headers. Recall@1, Recall@3 and MRR@3 are computed from the first three pages exposed by `wiki_search`, with the setting off and on. They describe this fixture only.
