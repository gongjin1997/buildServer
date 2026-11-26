每个业务迁移使用独立的有序目录。一次字典变更可以采用以下结构。

    20261201_001_release_note/ddl/001_create_table.sql
    20261201_001_release_note/dml/001_fill_values.sql

发布后保留目录及 SQL 原文。新增修正使用排序靠后的新目录。每个文件使用支持事务的 PostgreSQL SQL，事务由平台管理。平台本身的 schema 版本继续由 internal/store/migrations.json 管理。当前基线没有额外的业务 SQL。
