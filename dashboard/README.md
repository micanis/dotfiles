# Dotfiles Atlas

Hugo + Tailwind CSS standalone CLI + daisyUI で、dotfiles の4構成を比較する静的ダッシュボードです。Node.js・npm・node_modules は使いません。

## 開発

開発環境は Devbox に統一します。Nix・Devbox・Git・curl を用意し、リポジトリのルートで実行します。

```sh
cd dashboard
devbox run dev
```

`http://localhost:1313/` で表示します。`devbox shell` 内では `make dev` も使えます。Hugo・jq・make・Go は `devbox.json` と `devbox.lock` で管理します。

初回は `make setup` が Tailwind の standalone バイナリ、daisyUI の standalone 用プラグイン、使用する3個の Lucide SVG とライセンスを `.tools/` に取得します。バージョンと SHA-256 は `tools.lock.json` で固定し、ダウンロードしたファイルを検証します。macOS / Linux の arm64 / x86_64 に対応しています。SHA-256 の検証には `sha256sum` または `shasum` を使います。

`make dev` はデータ生成・CSS ビルドのあと、Hugo と Tailwind の監視をまとめて起動します。テンプレート・JS・CSS・Tailwind クラスの変更を検知して更新し、終了時は両方を停止します。dotfiles の変更後は別ターミナルで `devbox run -- make inventory` を実行してください。監視対象を追加する `hugo.toml` の mount 設定を変えた場合は再起動してください。

```sh
devbox run build             # データ生成・検証 → CSS → Hugo
devbox run -- make inventory  # パッケージ情報の再生成・検証
devbox run -- make css        # CSS だけビルド
devbox run -- make clean      # 生成物を削除（取得したツールは保持）
```

ビルド成果物は `public/` です。`HUGO_BASEURL` で公開先を指定できます。

## 構成と責務

```text
features/
  packages/
    templates/   # フィルター・導入元別の行・環境マス・詳細ダイアログ
    assets/      # フィルター状態・検索条件・詳細表示の JS
  setup/
    templates/   # OS別の一括インストールコマンド
    assets/      # コピーの初期化
    data/        # 環境別の導入手順
  inventory/
    export.nix   # flake の評価と取得対象
    export.sh    # Nix の実行・コミット情報・ファイル出力
    selection.nix # ローカル宣言に基づく選択／自動導入の分類
    audit.go     # 過去コミット比較と同環境の重複候補
    sizes.go     # Nix 容量メタデータの照会・キャッシュ
    cmd/         # export.sh から呼ぶ sizes・audit コマンド
    normalize.jq # パッケージの集約と環境別件数
    validate.*   # JSON 契約・件数・参照ファイルの検証
    data/        # 導入元の表示名・容量を取れない理由（HTML と JS 共通）
layouts/
  baseof.html    # 共通レイアウト
  index.html     # ページで使う機能の組み立て
  partials/shared/ # head・ヘッダー・フッター・アイコン
assets/
  app.js         # 画面機能の初期化
  main.css       # Tailwind・daisyUI の設定だけ
  shared/        # コンテキスト・日時
scripts/         # ツール取得・開発サーバー起動
tests/           # データ契約テスト・本番成果物のブラウザテスト
```

機能ごとのテンプレート・JS は同じディレクトリに置き、`hugo.toml` のローカル mount で Hugo に読み込ませます。画面の初期化は `app.js` にまとめます。JS の結合は Hugo 組み込みの `js.Build` を使います。見た目は daisyUI のコンポーネントと Tailwind のユーティリティで組み、独自の CSS ルールは書きません。角丸は Tailwind の `rounded-none` と daisyUI の半径トークンで無効にします。一覧を主画面にし、PC では左のサイドバーに検索・表示対象・導入元・環境をまとめます。サイドバーは daisyUI の `glass` を使い、ヘッダーのボタンでメイン一覧に重ねて開閉します。表示対象には現在の検索・導入元・環境での件数を添えます。一覧の幅は変えず、外側のクリックや Escape で閉じます。開閉状態をブラウザーに保存し、`/` で検索するときは再び開きます。表示対象は選択肢を見渡せるメニューにし、スマホでは一覧の上の横並びボタンとサイドバーの選択欄で切り替えます。glass は Tailwind のユーティリティでぼかし（20px）と彩度を強め、`--glass-opacity` などの変数で白の面と反射を濃くし、明るい内枠と深い影で一覧の上に浮かせます。スクロールバーは Tailwind のユーティリティで非表示にし、ホイール・タッチ・キーボードによるスクロールは維持します。選択状態と URL は共通です。パッケージ説明は詳細画面、生成日時や取得範囲は「データ情報」にまとめます。

Lucide は `tools.lock.json` でバージョンと各 SVG の SHA-256 を固定し、セットアップ時だけ CDN から取得します。共通 partial で HTML に埋め込み、閲覧時に CDN 通信やアイコン用 JavaScript は使いません。ライセンスはフッターから参照できます。現在の操作は標準の JavaScript と `<dialog>` で実装できるため、Alpine.js は追加していません。

新しい UI 機能は `features/<name>/templates` と `assets` を作り、mount・`app.js` の初期化処理を追加します。複数の機能から使う部品を `shared` に置きます。

## 一覧の構成

環境ごとの列を並べず、「パッケージ・導入元・バージョン・容量目安・対象環境」の5列で表示します。同じパッケージ・導入元・導入方法・バージョンを1行に集約します。対象環境は4環境を固定の位置に並べたマスで示し、導入されている環境は塗りつぶし、ない環境は小さな点にします。導入元は色付きの印、容量は最大値に対する横棒を添えます。導入元やバージョンが違う場合は別行に分けます。

行は `features/packages/templates/rows.html` で元データから生成します。元の inventory とユーザー／システムの区分は保持します。パッケージ名を選ぶとその導入経路の全環境、環境のマスを選ぶとその環境に絞った詳細を開きます。導入元・環境の絞り込みは同じ行に対して適用します。

スマホでは導入元とバージョンを名前の下に配置し、対象環境のマスと合わせて横スクロールなしで読めるようにします。表示件数はパッケージ数と導入経路数を分けて示します。

各列の見出しを押すと昇順／降順が切り替わります。初期状態はパッケージ名の昇順です。導入元は表示名、対象環境は導入されている環境名の並び、バージョンは数値を考慮した自然順で並べます。未取得のバージョンと容量は昇順・降順とも末尾に置きます。容量の範囲表示は取得できた最大値で並べます。同値の行は名前などで安定して並べます。スマホでは並び順の選択と方向の切り替えボタンを使います。

## 一括インストールコマンド

PC はサイドバーの「一括インストール」から、macOS・Linux GUI・Linux Headless の `curl ... | sh` を直接コピーできます。OS 名を展開するとコマンドも確認できます。スマホでは一覧下の「一括インストール」にまとめます。パッケージごとの導入コマンドは表示しません。

コマンドは `features/setup/data/setup.json` で管理し、既存の `bootstrap/install.sh` を使用します。NixOS はハードウェア設定を必要とし、curl による一括導入がないため未対応と表示します。コピー機能は共通の `assets/shared/copy.js` を使い、コピーできない場合はコマンドを展開・選択します。

## 選択したもの・変更・重複候補

初期表示は「自分で選んだもの」です。ローカルの `home.packages` / `environment.systemPackages` への直接追加と、`programs` / `services` / `networking` 配下の明示的な `enable = true` に対応する `package` / `finalPackage` / `dbusPackage` の derivation 一致から判定します。Cask / App Store も選択済みです。名前からは推測しません。上流のパッケージ一覧からのみ追加されたものは自動導入とし、不明なものは「すべて表示」で確認できます。詳細に分類と設定オプションを示します。この分類は直接導入されるパッケージが対象で、依存全体の分類ではありません。

表示対象を「前回から変更」にすると、追加・削除・バージョン・導入元・スコープの変更を表示し、詳細で以前と現在を確認できます。削除したパッケージはこの表示だけに現れ、宣言元リンクは比較元コミットを参照します。容量の取得状況やストアパスだけの変化は変更扱いにしません。

比較元は未コミット変更がある場合 `HEAD`、クリーンな場合 `HEAD^` です。CI は PR の base / push 前のコミットを使います。任意の比較元は `DASHBOARD_BASE_REF` で指定できます。

```sh
DASHBOARD_BASE_REF=HEAD~2 devbox run -- make inventory
```

現在のエクスポーターで `git archive` に展開した過去の構成を評価します。チェックアウトや環境への適用は行いません。結果はコミットとエクスポーターのハッシュをキーに `.tools/baselines/` に保存します。初回や過去構成の評価に失敗した場合は比較不可と表示し、全件を追加扱いにはしません。比較元コミットは画面に明示します。

「重複候補」は同一環境・同じ名前で異なる実体がある場合です。Nix はストアパス、その他は導入方法・導入元・バージョンで区別します。同じ実体がユーザー／システム両方に現れるだけの場合や、異なる環境での導入元違いは候補にしません。Nix の出力違いなど意図的な併用も含むため、自動削除はせず詳細で確認します。

## URL と表示状態

検索は `q`、環境は `env`、導入元は `source`、表示対象は `compare`（`selected` が既定、`all` / `automatic` / `changed` / `duplicates` / `common` / `different`）、並べ替えは `sort`（`name` / `provider` / `version` / `size` / `environment`）と `order`（`asc` / `desc`）に保存します。

```text
/dotfiles/?env=linux-gui&source=official-binary&q=codex
```

URL を共有・再読み込みしたときやブラウザの戻る／進むで表示条件を復元します。検索入力は履歴を置換し、選択変更とリセットは履歴を追加します。既定値は URL から省略し、不明な選択値は既定値に戻します。他のクエリパラメーターとハッシュは保持します。

## 容量の目安

一覧の容量は Nix の主出力と、その参照先を再帰的に含めた NAR サイズ（`closureSize`）です。単位は KiB / MiB / GiB です。実際のファイルシステムの使用量・追加インストール時の増加量・アンインストール時に空く容量とは異なります。共有依存を含むため、行の容量を単純合計しても環境全体の容量にはなりません。

同じ行でも環境や出力によって容量が違う場合は最小〜最大の範囲を表示します。取得できた分だけの範囲は「一部」と表示します。取得できない場合は理由を分けて表示します。Nix 以外の導入元は「対象外」、構成から作られるもの（Home Manager・nix-darwin・ローカル定義・Nix 生成）は「構成から生成」、llm-agents・Paseo・charla は「外部 flake」、公式バイナリは「公式バイナリ」、それ以外は「未取得」です。これらは公式キャッシュに無いため、集計したマシンのストアにある場合だけ取得できます。理由と導入元の対応は `features/inventory/data/size_reasons.json` で管理し、HTML と JS で共有します。公式キャッシュへの問い合わせは20件ずつ並列に行い、時間切れになった分だけを未取得にします。環境のマスから詳細を開くと、その環境の依存込み容量・主出力の NAR サイズ・取得元・確認日時が分かります。スマホでは取得できた容量を名前の下に表示します。

`features/inventory/sizes.go` は Go の標準ライブラリだけを使い、`nix path-info --json --closure-size` でローカルストアを照会し、不明なパスは公式バイナリキャッシュのメタデータを照会します。パッケージをビルド・取得・インストールするコマンドは実行しません。照会の上限はローカル15秒、リモートは20件ごとに45秒です。照会失敗やキャッシュ未登録は「未取得」とし、0バイトにはしません。Homebrew Cask / Mac App Store はこの容量計測に未対応です。取得できる範囲はローカルと CI で異なる場合があります。

サイズは immutable なストアパスをキーに `.tools/package-sizes.json` に保存します。取得済みの値は再利用し、未取得のリモート照会は1時間キャッシュします。未取得でも新たにローカルへ導入されたパスは次回の生成で再確認します。強制再照会は次のコマンドです。

```sh
devbox run -- go run ./features/inventory/cmd/sizes -refresh data/inventory.json
```

生成中の一時ファイルは `.tools/` に置き、容量収集と検証を終えてから `data/inventory.json` に置き換えます。開発サーバーが途中の JSON を読むことを防ぎます。

## 検証

```sh
devbox run build
devbox run check                  # JSON・リンク・データ契約・代表的な導入経路・容量収集
devbox run test:browser:install   # 初回だけ Chromium を取得
devbox run test:browser           # 本番ビルドに対するブラウザテスト
```

データ生成では `schemaVersion: 1` の形式、4構成の存在、ID の一意性、導入元、環境別件数、参照パス、ストアパス、容量の型と整合性を検証します。参照元はリポジトリ内にある実ファイルに限り、上流モジュールの表示用パスはファイル確認から除外します。不正なデータは既存の JSON と置き換える前に停止します。

データのテストには Go 標準の testing、ブラウザテストには playwright-go と Chromium を使います（`tests/browser`、ビルドタグ `browser` 付き）。Go の依存は `go.mod` と `go.sum` に固定し、プロジェクト内に npm 環境は作りません。playwright-go を更新するときは次を実行します。

```sh
devbox run -- go get github.com/mxschmitt/playwright-go@<version> && devbox run -- go mod tidy
```

ブラウザテストは `public/` を一時的なローカルサーバーで配信します。生成物から公開先のサブパスを読み取り、GitHub Pages と同じ `/dotfiles/` 配下も検証します。検索・組み合わせた絞り込み・各列の並べ替え・URL 復元・履歴・キーボードとフォーカス・角丸がないこと・スマホで横スクロールせず読めること・JavaScript 無効時の表示・外部通信が発生しないことを確認します。失敗時のスクリーンショットとトレースは `test-results/` に保存します。

Linux でブラウザのシステム依存が未導入の場合は、`devbox run -- make browser-install BROWSER_INSTALL_FLAGS=--with-deps` を実行します。CI ではこの手順を使います。

## 表示内容と取得範囲

- パッケージ・導入元・バージョンを一覧化し、対象環境をマスに集約
- 名前・説明の検索、環境・導入元の絞り込み、共通項目・差分の表示
- 導入方法、配布元、評価済みバージョン、ユーザー／システムの区分
- 宣言元へのコミット固定リンク（取得できない場合は構成の入口）

取得対象は `home.packages`、`environment.systemPackages`、Homebrew Cask、Mac App Store です。`programs.*.enable` やサービス設定から上記一覧へ追加されたパッケージも含みます。生成された補助パッケージも表示されます。依存パッケージ全件を行として追加すること、フォント専用一覧、Devbox の開発環境、Homebrew Formula、手動で入れたものは対象外です（容量には主出力の依存先を含みます）。Cask と App Store のバージョンは取得しません。

`features/inventory/export.nix` が flake を評価し、jq で `data/inventory.json` に整形します。パッケージのビルドや構成の適用は行いません。生成データ・公開ファイル・取得したツールは Git 管理対象外です。

導入元は固定した外部 flake のパッケージとの一致や `meta.position` から判定し、判定できない項目は「Nix 生成・その他」と表示します。

Home Manager standalone と nix-darwin / NixOS 内の Home Manager の宣言元は、評価済みオプションの `definitionsWithLocations` から取得します。明示的な選択を確認できた場合は、そのローカル宣言元を優先します。Cask / App Store の宣言元は、現在の `modules/darwin/apps.nix` に対応するアダプターです。配置を変えたら更新してください。

実機への適用状態は確認しません。ローカルの未コミット変更を含む場合、画面のコミットへのリンクと内容が異なることがあります。

## GitHub Pages

リポジトリの **Settings → Pages → Source → GitHub Actions** を選択してください。`main` への push または手動実行でデータ生成・ビルド・公開します。PR ではビルドまで実行し、公開しません。

ワークフローも Devbox を使い、`devbox run build` → データ検証 → Chromium テストを通過した成果物だけ公開します。失敗時はブラウザテストの証跡を Actions の artifact に保存します。開発ツールは `devbox.lock`、Tailwind・daisyUI・Lucide は `tools.lock.json` で固定します。dotfiles の評価にはルートの `flake.lock` を使います。公開するのはパッケージ用メタデータのみで、ホスト設定全体を JSON に出力しません。
