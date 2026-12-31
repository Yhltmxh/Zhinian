# 小狼毫与雾凇拼音共存验证

**先在隔离副本验证。** 本页给出[输入法接入](roadmap.md#小狼毫与雾凇拼音)的候选配置和实测边界。知年已支持[独立导出和回退](../README.md#独立导出和回退)，实际小狼毫挂载与上屏仍待隔离验证。以下样本全为合成数据，不能直接覆盖现用文件。

## 先判断能否挂载

1. 记录小狼毫、引擎和雾凇版本，确认常用方案的 `schema_id`。先在独立 Windows 测试账户或虚拟机中部署公开配置，复现必要的脱敏定制。不要把测试目录指向日用目录或同步盘，不带入学习库。引擎测试可显式指定临时共享、用户、构建与日志目录。
2. 用中文模式记下普通词、旧扩展词、旧短语、常用简拼、英文、日期与自定按键的表现。核对生效的 `translator/dictionary`、`translator/packs`、`engine/translators`、`custom_phrase/user_dict`、过滤器与其他方案的引用。记录原补丁及两份目标文件是否存在，保留原件和校验值。
3. 只在能保留原方案的副本里试下面的步骤。检查 `zhinian`、`zhinian_phrase`、同名文件和编译表。除能核实属于本次挂载的项外，任何同名占用都停在独立导出，包括已知的人工文件。升级、同步或手改后重新核对，旧结论不自动沿用。

| 现场 | 处理办法 |
|---|---|
| 雾凇全拼 `rime_ice`，主词典为 `rime_ice` | 试用扩展包和独立短语表，分别确认两路候选 |
| 已有扩展包、改名短语表或个人补丁 | 保持原有顺序和引用。在原列表末尾各加一项，比较编译结果和实际候选 |
| 也用九键、双拼、派生方案或深度定制 | 先逐个比较生效配置。[九键](https://github.com/iDvel/rime-ice/blob/1b6b7d8f02889df9a7fb17e6597bcb4b3835c8f9/t9.schema.yaml)引用全拼，[小鹤双拼](https://github.com/iDvel/rime-ice/blob/1b6b7d8f02889df9a7fb17e6597bcb4b3835c8f9/double_pinyin_flypy.schema.yaml)另有拼写规则和短语表。不能把全拼补丁套给其他方案 |
| 引擎不明、合并关系不清、影响了未同意的方案，或必须替换旧表 | 只保留独立导出，列出未验证项。无需为此升级、重装或改用另一套方案 |

## 两份样本与一处补丁

第一版的 `zhinian.dict.yaml` 如下。字段间是实际 Tab，拼音音节间是半角空格。两份文件均用 UTF-8 无 BOM、LF，末尾换行。

```text
# Rime dictionary
# encoding: utf-8
---
name: zhinian
version: "1"
sort: by_weight
use_preset_vocabulary: false
...
知年	zhi nian	100
知年青湖	zhi nian qing hu	100
```

同版的 `zhinian_phrase.txt` 如下。`znhx` 专测与旧短语重码，实际使用优先换码。

```text
# Rime table
# coding: utf-8
#@/db_name	zhinian_phrase.txt
#@/db_type	tabledb
知年测试短语	zncs	1
知年同码	znhx	1
```

在隔离用户目录放入同版两份文件。按 [Rime 定制说明](https://github.com/rime/home/wiki/CustomizationGuide)，首次由人合入 `rime_ice.custom.yaml`。以下完整示例只适用于原来没有此补丁文件的副本。

```yaml
patch:
  "translator/packs/+": [zhinian]
  "engine/translators/+": [table_translator@zhinian_phrase]
  zhinian_phrase:
    dictionary: ""
    user_dict: zhinian_phrase
    db_class: stabledb
    enable_completion: false
    enable_sentence: false
    initial_quality: 5
```

- 已有 `patch` 时只合入缺少的项。已有 `"translator/packs/+": [ice_user]` 就把该值改成 `[ice_user, zhinian]`。翻译器列表同理。避免重复键、重复挂载或整表替换。遇到整段覆盖、索引补丁或多处引用，先理清实际顺序。
- [雾凇主词典](https://github.com/iDvel/rime-ice/blob/1b6b7d8f02889df9a7fb17e6597bcb4b3835c8f9/rime_ice.dict.yaml)用 `import_tables` 组织原表。这里通过[词典扩展包](https://github.com/rime/home/wiki/DictionaryPack)沿用主表音节，避免修改上游词典或复制整份导入列表。不要把 `import_tables` 当作方案补丁键。
- [雾凇全拼](https://github.com/iDvel/rime-ice/blob/1b6b7d8f02889df9a7fb17e6597bcb4b3835c8f9/rime_ice.schema.yaml)已有 `table_translator@custom_phrase`。保留它的 `user_dict` 和权重，另挂[只读文本表](https://github.com/rime/librime/blob/1.18.0/src/rime/dict/table_db.cc#L69-L76)。`user_dict` 不带扩展名。示例的 5 低于上游短语的 99，仍可能改变简拼排序。不要承诺置顶或原候选位置不变。

## 更新、回退与撤下

用两份从同一基线建立的隔离副本。第一份全程只查候选，按下表判断版本变化。第二份再实际选词，核对上屏、重启、学习和原有功能。不要为了复测清空学习库。

1. **重新部署并试打**　在小狼毫菜单选择「重新部署」，等完成后重新打开输入窗口，核对当前方案。对照生效的 `build/*.schema.yaml`，只读、不编辑。输入下表各码，在第一份副本只查看候选。补测旧词、原短语、简拼、英文和快捷键，检查是否多了报错。
2. **更新**　保留第一版。第二版仅将词典版本改为 `"2"`、末行改为 `知年葵湖<Tab>zhi nian kui hu<Tab>100`，将短语的“知年测试短语”改为“知年第二版”。用实际 Tab。先手动逐份比对挂载文件与[准备换下的那一版](ime-design.md#用哪一版比较)，两份都相符才整对复制新版，核实完整后再部署。跳过某次导出时仍以挂载的那对文件为准。遇到混版、复制中断、同步冲突或外改，保留两边，停止换表和部署，核清后再整对恢复。
3. **回退**　取已核对的第一版整对文件，按同样步骤重新部署。第一版特有候选恢复，第二版特有候选撤下。不能只看“知年”，两版都有这个词。
4. **撤下**　只撤销本次添加的两项列表成员和独立配置块，保留后续的人工改动。重新部署，核对原功能和生效配置，最后才移走确属本次的两份源文件。[编译器可以复用旧表](https://github.com/rime/librime/blob/1.18.0/src/rime/dict/dict_compiler.cc#L361-L375)，只删除源文件可能仍出词。不要清空 `build/`、`*.userdb` 或同步目录。已经学过的词也可能继续出现，撤下不等于清除历史。

| 输入 | 第一版 | 第二版 | 回退第一版 |
|---|---|---|---|
| `zhinian` | 知年 | 知年 | 知年 |
| `zhinianqinghu` | 知年青湖 | 无该词 | 知年青湖 |
| `zhiniankuihu` | 无该词 | 知年葵湖 | 无该词 |
| `zncs` | 知年测试短语 | 知年第二版 | 知年测试短语 |
| `znc` | 不提前给出该短语 | 同左 | 同左 |

若基线已有同名候选，用事先确认不存在的合成词替换并记录。短码即使没绑旧短语也可能是常用简拼。旧功能受干扰时，换码或撤下并复验，不靠提高权重挤掉原候选。

## 离线复核

在仓库根运行 `go test -count=1 -v ./internal/ime -run TestIce`。无需安装输入法。对照[第一版](../internal/ime/testdata/v1/zhinian.dict.yaml)和[第二版](../internal/ime/testdata/v2/zhinian.dict.yaml)及各自的短语表，逐字节核对两词两句、版本和重码。`ice.json` 仅摘取下面两组记录涉及的配置字段，合成旧补丁与九键继承分别核对。空目录、同名占用、丢一表和只移走词库源文件使用独立临时副本。编译表用占位文件表示。

两组雾凇快照的 `cn_dicts/8105.dict.yaml` 正文以 `...` 后的非注释行为准，按 Tab 取第二列，仅收全小写英文字母的音节。各自按字节序去重排序，逐行加 LF，均为 414 项，SHA-256 为 `292015cc0218441b6d7d8d5f92f3d796ecc52c27e40a4dcd6685008beaa27035`。仓库只保留[音节拼写](../internal/ime/syllables.go)，不带字音映射。`go test -count=1 ./internal/ime` 会复核该清单及两版交错录入后的输出字节。

这项检查固定了试验输入、预期差异和撤下条件，不运行引擎，也不解析个人补丁。仅已记录的全拼组合可继续在隔离环境试验。其他方案、未知占用或部分缺件只做独立导出。更新引擎或快照后须另验。

## 引擎实测记录

2026-12-30，在 Windows 临时目录先按官方发布摘要校验小狼毫再解包。分别加载随包的 x64 `rime.dll` 和共享数据，用下列公开雾凇配置作用户目录。每轮新进程经 [Rime API](https://github.com/rime/librime/blob/1.18.0/src/rime_api.h) 执行 `deploy`，新建会话并选择 `rime_ice`，用 `simulate_key_sequence` 输入，逐码清空组合，核对前 10 个候选。未运行安装程序或接触日用配置。

| 小狼毫 | 引擎自报 | 雾凇快照 | 默认方案列表下的全拼结果 |
|---|---|---|---|
| [0.17.4](https://github.com/rime/weasel/releases/tag/0.17.4) | 1.13.1 | [2025-09-26](https://github.com/iDvel/rime-ice/tree/fe40df58703cb7f0c98bdb6a9e2f62cdb1a9744d) | 基线 → 第一版 → 第二版 → 第一版 → 撤下，符合上表 |
| [0.18.0](https://github.com/rime/weasel/releases/tag/0.18.0) | 1.18.0 | [2026-12-23](https://github.com/iDvel/rime-ice/tree/1b6b7d8f02889df9a7fb17e6597bcb4b3835c8f9) | 同上。基线和挂载后均有 OpenCC 配置格式警告，转换效果待验 |

两组的“知年”都排在第 5 位，`zncs` 首选从普通简拼变成新短语。比较每组 11 份编译方案，忽略构建元数据。全拼仅增加上面的三处配置，`t9` 继承了扩展包和短语配置块，但未追加短语翻译器，其他方案未见差异。撤下后全部回到基线。只在全拼上查过候选。

**另用 0.18.0 限全拼复测**　原补丁设每页 7 项、拼写提示 6，合成旧短语用 `znlj` 和 `znhx`。同码时原短语仍在首位，新增项在第二位。又试了已有 `ice_user` 包（云杉珏，`yun shan jue`）及改名的 `my_phrases.txt`（原有自定义短语，`oldcode`），合并和撤下后均可查到。分别把一个表减到只剩文件头，另一个仍正常。保留挂载却移走两个源文件时，第一版词仍出现，短语消失。

**学习对照**　另在 0.18.0 的新副本用引擎接口选中第二版的“知年葵湖”和“知年第二版”，核对引擎返回的提交文本。回退第一版后，短语恢复为“知年测试短语”。“知年葵湖”在回退、撤下补丁后都仍排首位。未选词的对照副本没有这一现象。已学习的环境要核对生效配置和文件，不能单凭某个词仍出现判定回退失败。

**证据边界**　只证明上述引擎与配置组合在合成样本上的表现。小狼毫菜单部署、实际应用上屏、个人补丁、同步工具、升级和知年导出链路均待验证。
