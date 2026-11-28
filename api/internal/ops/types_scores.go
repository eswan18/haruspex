package ops

func init() {
	registerTypes("3.12 Scores",
		CompetitionScore{}, UserScore{}, UserCategoryScore{}, UserScoreBreakdown{}, UserForecastScore{}, ScoredOption{})
}

// CompetitionScore is the leaderboard feed (E46). The arrays are in the
// database's group order; ranking is the frontend's.
type CompetitionScore struct {
	OverallScores  []UserScore         `json:"overall_scores"`
	CategoryScores []UserCategoryScore `json:"category_scores"`
	// IncompleteUserIDs lists the scored forecasters who have not forecast
	// every non-voided prop. exclude_incomplete never filters it.
	IncompleteUserIDs []int64 `json:"incomplete_user_ids"`
}

// UserScore is one forecaster's mean per-prop score; lower is better.
type UserScore struct {
	UserID   int64   `json:"user_id"`
	UserName string  `json:"user_name"`
	Score    float64 `json:"score"`
}

// UserCategoryScore is one forecaster's mean score in one category.
type UserCategoryScore struct {
	UserID     int64   `json:"user_id"`
	UserName   string  `json:"user_name"`
	CategoryID int64   `json:"category_id"`
	Score      float64 `json:"score"`
}

// UserScoreBreakdown is one forecaster's scores in a competition (E47).
type UserScoreBreakdown struct {
	UserID         int64               `json:"user_id"`
	UserName       string              `json:"user_name"`
	OverallScore   float64             `json:"overall_score"`
	CategoryScores []UserCategoryScore `json:"category_scores"`
	// ForecastScores is ordered by category id, then prop id.
	ForecastScores []UserForecastScore `json:"forecast_scores"`
}

// UserForecastScore is one scored forecast in a breakdown.
type UserForecastScore struct {
	ForecastID   int64    `json:"forecast_id"`
	PropID       int64    `json:"prop_id"`
	PropText     string   `json:"prop_text"`
	CategoryID   *int64   `json:"category_id"`
	CategoryName *string  `json:"category_name"`
	Kind         PropKind `json:"kind"`
	// Forecast and Resolution are set for a binary prop and null for a
	// choice prop, whose values are per option.
	Forecast   *float64 `json:"forecast"`
	Resolution *bool    `json:"resolution"`
	Score      *float64 `json:"score"`
	// Options is empty for a binary prop; by position for a choice prop.
	Options []ScoredOption `json:"options"`
}

// ScoredOption is one option of a scored choice forecast. A missing
// probability is 0 and a missing outcome false, never null: the old code
// defaulted them.
type ScoredOption struct {
	Text         string  `json:"text"`
	UserForecast float64 `json:"user_forecast"`
	Outcome      bool    `json:"outcome"`
}
