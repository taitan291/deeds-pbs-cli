# deeds-pbs-cli

**Deeds-DcS**（Digital Electronics Education and Design Suite）の回路保存ファイル（`.pbs`）を CLI・スクリプト・AI から扱うための **非公式 Go 製 CLI ツール** です。

> **免責事項**: 本ツールは個人学習・研究目的の非公式ツールであり、University of Genoa および Deeds 開発元とは一切関係ありません。Deeds 本体のバイナリや公式サンプルファイルは含まれていません。

---

## 主な機能

- **バイナリ解析・完全可逆変換**
  - `.pbs` ↔ Raw JSON のロスレス相互変換（`dump` / `pack`）
  - 日本語ラベルは Deeds-DcS が CP932 で保存するため、元のバイト列を `label_hex` に併記します。ラベルを書き換えるときは `label_hex` を削除してください
- **ネットリスト抽出・整合性検証**
  - ワイヤー・分岐点・バスを辿って論理ネットリストを復元（`inspect`）
  - 双方向ポインタ整合性・正規化座標・分岐点ルールを検査（`validate`）
- **組み合わせ回路シミュレータ**
  - 個別入力評価・全パターン真理値表生成（`sim`）
- **高レベル JSON からの `.pbs` 自動生成**
  - 自動配置 ＋ **障害物回避 A\* マンハッタン自動配線** ＋ 任意 `waypoints` 指定（`build`）
  - 生成ファイル（`V= 1.026` 形式）は最新の Deeds-DcS（`V= 1.043`）でそのまま開いてシミュレーション可能
- **ピン配置の自動抽出**
  - 配線済み `.pbs` から素子の内部ピン番号・相対座標 `(dx, dy)`・入出力フラグを自動抽出（`extract-pins`）

---

## ビルド

Go 1.24 以上（標準ライブラリのみ・外部依存なし）:

```powershell
go build -o deeds-pbs.exe .\cmd\deeds-pbs
```

---

## コマンド一覧

```powershell
# 回路の素子一覧・ネットリスト表示（AI 向けには --json）
.\deeds-pbs.exe inspect circuit.pbs
.\deeds-pbs.exe inspect circuit.pbs --json

# 完全可逆な Raw JSON へのダンプ＆再パック
.\deeds-pbs.exe dump circuit.pbs -o raw.json
.\deeds-pbs.exe pack raw.json -o edited.pbs

# 高レベルネットリスト JSON から新規 .pbs 生成
.\deeds-pbs.exe build examples\half_adder.json -o examples\half_adder.pbs
.\deeds-pbs.exe build spec.json -o out.pbs --pins custom_pins.json

# 配線・双方向リンク・分岐点の整合性チェック
.\deeds-pbs.exe validate examples\half_adder.pbs

# 組み合わせ回路シミュレーション（真理値表 / 個別入力）
.\deeds-pbs.exe sim --truth-table examples\half_adder.pbs
.\deeds-pbs.exe sim --in A=1,B=0 examples\half_adder.pbs

# 登録済み素子カタログ・ピン座標＆バウンディングボックス情報（AI 連携用）
.\deeds-pbs.exe catalog
.\deeds-pbs.exe catalog --category gate
.\deeds-pbs.exe catalog --pins-info --json

# 配線済み .pbs から新規素子のピン定義を自動抽出
.\deeds-pbs.exe extract-pins wired_sample.pbs -o extracted_pins.json
```

---

## `build` 用 JSON フォーマット仕様

```json
{
  "components": [
    { "name": "A", "type": "INPUT", "label": "A", "x": 8, "y": 16 },
    { "name": "B", "type": "INPUT", "label": "B", "x": 8, "y": 40 },
    { "name": "U_XOR", "type": "XOR2" },
    { "name": "U_AND", "type": "AND2" },
    { "name": "S", "type": "OUTPUT", "label": "S" },
    { "name": "C", "type": "OUTPUT", "label": "C" }
  ],
  "connections": [
    { "from": "A.out", "to": "U_XOR.in0" },
    { "from": "A.out", "to": "U_AND.in0", "waypoints": [[30, 30]] },
    { "from": "B.out", "to": "U_XOR.in1" },
    { "from": "B.out", "to": "U_AND.in1" },
    { "from": "U_XOR.out", "to": "S.in" },
    { "from": "U_AND.out", "to": "C.in" }
  ]
}
```

### `components` フィールド
| フィールド | 必須 | 説明 |
|---|---|---|
| `name` | 必須 | JSON 内で接続先を参照するための一意な識別名 |
| `type` | 必須 | 素子エイリアス（大小文字無視）または `"0x1120"` 形式の 16 進 ID |
| `label` | 任意 | Deeds-DcS 上のラベル（省略時 `INPUT`/`OUTPUT` は `name` を使用） |
| `x`, `y` | 任意 | 配置座標（2 の倍数）。省略時は接続深さから自動配置 |
| `orient` | 任意 | 向き（`0=右`, `1=上`, `2=左`, `3=下` / デフォルト `0`） |

### `connections` フィールド
| フィールド | 必須 | 説明 |
|---|---|---|
| `from` | 必須 | 出力側（`<name>.<pin>`） |
| `to` | 必須 | 入力側（`<name>.<pin>`） |
| `waypoints` | 任意 | A\* ルータの経由点 `[[x, y], ...]`（区間ごとに障害物回避接続） |
| `path` | 任意 | **完全座標指定**の折れ線 `[[x, y], ...]`（A\* を使わずそのまま直線接続） |

### `rails` フィールド（任意・母線モード）
```json
"rails": [
  { "source": "A3.out", "x": 52 },
  { "source": "A2.out", "x": 56 },
  { "source": "NA2.out", "x": 60 }
]
```
指定した出力信号を `x` 座標に縦母線（バックボーン）として真っ直ぐ引き、各ゲートへ水平タップで接続します。`rails`・`path` は A\* より先に確定するため、残りの自動配線と安全に混在できます。

### 主な対応 `type`（`build` 用ピン登録済み）
- **入力**: `INPUT` (`SWITCH`), `CLOCK`, `PUSHBUTTON`, `RESET`, `CONST0`, `CONST1`, `DIP4`, `DIP8`, `HEX4`, `HEX8`
- **出力・表示**: `OUTPUT` (`LED`), `7SEG` (`a`〜`g`, `dp`), `HEXDISP4` (`in0`〜`in3`), `HEXDISP8` (`in0`〜`in7`)
- **基本ゲート**: `BUF`, `NOT`, `TSBUF`, `TSNOT`, `TSBIDIR`
- **多入力ゲート**: `AND2`〜`AND8`, `NAND2`〜`NAND8`, `OR2`〜`OR8`, `NOR2`〜`NOR8`, `XOR2`〜`XOR8`, `XNOR2`〜`XNOR8`（ピン名: `out`, `in0`〜`in(N-1)`）

---

## ドキュメント（`docs/`）

手動配置・PLA 格子配線・検証の詳細仕様は `docs/` 配下にまとめています。AI エージェントやスクリプトから高精度な回路を生成する際は、まず以下の 2 つを参照してください。

- [docs/json-spec.md](docs/json-spec.md) — `build` 用 JSON フォーマット完全仕様・`rails` / `path` / A\* の処理順序
- [docs/geometry-and-routing.md](docs/geometry-and-routing.md) — 座標系・`orient` 回転・ピン配置・4-way 回避・PLA 格子＆余剰母線の引き方
- [docs/validation-and-sim.md](docs/validation-and-sim.md) — `validate` ルール・`sim` の対応範囲・`7SEG` 等の代替検証手順
- [docs/extending-catalog.md](docs/extending-catalog.md) — `extract-pins` を使った新規素子の追加手順

---

## 新しい素子を追加する方法

1. Deeds-DcS 上で追加したい素子を配置し、全ピンに短いワイヤー（1〜2 マス）を繋いで `.pbs` 保存する
2. `deeds-pbs extract-pins sample.pbs` を実行して `type_id` とピン相対座標 JSON を取得
3. [internal/catalog/catalog.json](internal/catalog/catalog.json) と [internal/catalog/pins.json](internal/catalog/pins.json) に追記して再ビルド（または `build --pins` で一時適用）

---

## ディレクトリ構成

```text
cmd/deeds-pbs/       CLI エントリポイント
internal/pbs/        .pbs バイナリパーサー＆シリアライザ (V=1.023〜1.037 / V=1.043)
internal/catalog/    埋め込み素子辞書 (catalog.json / pins.json) とバウンディングボックス
internal/netlist/    ワイヤー・分岐点・バスからのネットリスト復元
internal/validate/   双方向リンク・分岐点ルール検証
internal/sim/        組み合わせ回路シミュレータ
internal/builder/    自動配置＋障害物回避 A* ルータ
examples/            サンプルネットリスト JSON
```
