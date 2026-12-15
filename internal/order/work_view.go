package order

// ValidWorkView 限定待办筛选值，不接受任意 SQL 片段。
func ValidWorkView(view string) bool {
	return view == "" || view == "first" || view == "continue" || view == "pending"
}

// WorkViewSQL 使用固定谓词，p 必须为 ProgressJoinSQL 的预留汇总别名。
func WorkViewSQL(view string) string {
	switch view {
	case "first":
		return " AND COALESCE(p.remaining,0)>0 AND COALESCE(p.shipped,0)=0"
	case "continue":
		return " AND COALESCE(p.remaining,0)>0 AND COALESCE(p.shipped,0)>0"
	case "pending":
		return " AND COALESCE(p.remaining,0)>0"
	}
	return ""
}
