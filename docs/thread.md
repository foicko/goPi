# 会话显示对照和复测

本机 Codex 26.1215.4371 的窗口被桌面自动化策略阻止。以下对照来自公开桌面截图及用户记录，不能据此推断内部实现或动效时长。

| 观察依据 | goPi 的取舍 |
| --- | --- |
| [操作与正文穿插的桌面截图](https://cloud.tencent.com/developer/article/2632520) | 独立保留说明文字，连续工具使用紧凑摘要 |
| [桌面用户报告的 Worked for 反复收展](https://github.com/openai/codex/issues/65908) | 正文分隔操作，状态变化不替用户开合 |
| [持续展开需求](https://github.com/openai/codex/issues/34430) 与 [命令显示偏好](https://github.com/openai/codex/issues/45088) | 显式选择优先于自动状态 |
| [App Server 事件](https://developers.openai.com/codex/app-server) | 复用 goPi 事件，区分内容增量和结构变化 |

从根目录执行 `cargo +stable-x86_64-pc-windows-msvc test --release --locked --manifest-path desktop/Cargo.toml command_churn -- --nocapture`。统计每次事件后虚拟列表项数减少的次数。耗时包含 JSON 构造与状态更新，不含 GPU 绘制。旧版每条命令成功都会让工具行并入思考行。

人工复测时分别检查底部跟随、上滚阅读、展开长输出、切换会话、并行成功和失败、待审批。留意标题是否移位、同一操作是否重复、已读正文是否离开视口。
