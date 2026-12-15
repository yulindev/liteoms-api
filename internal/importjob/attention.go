package importjob

// AttentionSQL 以任务项为单位，只统计需人工关注的阻塞与失败状态，不含自动重试等待。
const AttentionSQL = " AND i.status IN ('blocked','failed')"
