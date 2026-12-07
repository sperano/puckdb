package xgfeature

import "math"

const (
	rinkHalfLength         = 100
	rinkHalfWidth          = 42
	goalLine               = 89
	secondsPerMinute       = 60
	clockLength            = 5
	clockSeparator         = 2
	decimalBase            = 10
	maxSituationCode       = 1661
	minSkaters             = 3
	maxSkaters             = 6
	maxPlayers             = 6
	regulationMinutes      = 20
	regularOvertimeMinutes = 5
	degreesPerRadian       = 180 / math.Pi
)

func makeRow(game Game, event placedEvent) Row {
	raw := event.raw
	row := Row{GameID: game.ID, Season: game.Season, GameDate: game.Date, GameType: game.GameType,
		EventID: raw.EventID, Period: raw.Period, PeriodType: raw.PeriodType, Clock: raw.Clock,
		ElapsedSeconds: clone(event.clock), SortOrder: raw.SortOrder, Type: raw.Type, IsGoal: raw.Type == "goal",
		TeamID: clone(raw.OwnerTeamID), GoalieID: clone(raw.GoalieInNetID), ShotType: raw.ShotType,
		RawX: clone(raw.X), RawY: clone(raw.Y), HomeTeamDefendingSide: raw.HomeTeamDefendingSide,
		RawSituation: clone(raw.Situation), Exclusions: []Exclusion{}}
	if raw.PeriodType == "SO" {
		row.exclude(ExcludeShootout)
	}
	if raw.Period <= 0 || (raw.PeriodType != "REG" && raw.PeriodType != "OT" && raw.PeriodType != "SO") {
		row.exclude(ExcludeInvalidPeriod)
	}
	if raw.Clock == "" {
		row.exclude(ExcludeMissingClock)
	} else if event.clock == nil {
		row.exclude(ExcludeInvalidClock)
	}
	ownerValid := validateOwner(&row, game)
	row.AttackDirection = direction(&row, game, ownerValid)
	locateRow(&row)
	setShooter(&row, raw)
	if raw.Situation == nil {
		row.exclude(ExcludeMissingSituation)
	} else {
		var ok bool
		row.Situation, ok = decodeSituation(*raw.Situation, raw.OwnerTeamID, game)
		if !ok {
			row.exclude(ExcludeInvalidSituation)
		}
	}
	row.Eligible = len(row.Exclusions) == 0
	return row
}

func (row *Row) exclude(reason Exclusion) { row.Exclusions = append(row.Exclusions, reason) }

func validateOwner(row *Row, game Game) bool {
	if row.TeamID == nil {
		row.exclude(ExcludeMissingOwner)
		return false
	}
	if *row.TeamID <= 0 || game.HomeTeamID == game.AwayTeamID ||
		(*row.TeamID != game.HomeTeamID && *row.TeamID != game.AwayTeamID) {
		row.exclude(ExcludeInvalidOwner)
		return false
	}
	return true
}

func direction(row *Row, game Game, ownerValid bool) *int32 {
	var sign int32
	switch row.HomeTeamDefendingSide {
	case "left":
		sign = 1
	case "right":
		sign = -1
	case "":
		row.exclude(ExcludeMissingDirection)
	default:
		row.exclude(ExcludeInvalidDirection)
	}
	if sign == 0 || !ownerValid {
		return nil
	}
	if *row.TeamID == game.AwayTeamID {
		sign = -sign
	}
	return &sign
}

func locateRow(row *Row) {
	if row.RawX == nil || row.RawY == nil {
		row.exclude(ExcludeMissingCoordinate)
		return
	}
	point := validPoint(row.RawX, row.RawY)
	if point == nil {
		row.exclude(ExcludeInvalidCoordinate)
		return
	}
	if row.AttackDirection == nil {
		return
	}
	row.Location = normalize(point, *row.AttackDirection)
	distance := math.Hypot(goalLine-row.Location.X, row.Location.Y)
	angle := math.Atan2(math.Abs(row.Location.Y), goalLine-row.Location.X) * degreesPerRadian
	row.Distance, row.Angle = &distance, &angle
}

func setShooter(row *Row, raw RawEvent) {
	row.ShooterID = clone(raw.ShootingPlayerID)
	if row.IsGoal {
		row.ShooterID = clone(raw.ScoringPlayerID)
	}
	if row.ShooterID == nil {
		row.exclude(ExcludeMissingShooter)
	} else if *row.ShooterID <= 0 {
		row.exclude(ExcludeInvalidShooter)
	}
}

func parseClock(clock string) *int32 {
	if len(clock) != clockLength || clock[clockSeparator] != ':' {
		return nil
	}
	for i := range clock {
		if i != clockSeparator && (clock[i] < '0' || clock[i] > '9') {
			return nil
		}
	}
	minutes := int32(clock[0]-'0')*decimalBase + int32(clock[1]-'0')
	seconds := int32(clock[3]-'0')*decimalBase + int32(clock[4]-'0')
	if seconds >= secondsPerMinute {
		return nil
	}
	result := minutes*secondsPerMinute + seconds
	return &result
}

func eventClock(game Game, event RawEvent) *int32 {
	clock := parseClock(event.Clock)
	if clock == nil {
		return nil
	}
	minutes := int32(regulationMinutes)
	if event.PeriodType == "OT" && game.GameType == "regular_season" {
		minutes = regularOvertimeMinutes
	}
	if (event.PeriodType == "REG" || event.PeriodType == "OT") && *clock > minutes*secondsPerMinute {
		return nil
	}
	return clock
}

func validPoint(x, y *int32) *Point {
	if x == nil || y == nil || *x < -rinkHalfLength || *x > rinkHalfLength || *y < -rinkHalfWidth || *y > rinkHalfWidth {
		return nil
	}
	return &Point{float64(*x), float64(*y)}
}

func normalize(point *Point, sign int32) *Point {
	return &Point{point.X * float64(sign), point.Y * float64(sign)}
}

func priorFeatures(prior *placedEvent, current placedEvent, location *Point, sign *int32) *Prior {
	if prior == nil {
		return nil
	}
	result := &Prior{EventID: prior.raw.EventID, Type: prior.raw.Type,
		TeamID: clone(prior.raw.OwnerTeamID), Seconds: *current.clock - *prior.clock}
	point := validPoint(prior.raw.X, prior.raw.Y)
	if point == nil || sign == nil {
		return result
	}
	result.Location = normalize(point, *sign)
	if location == nil {
		return result
	}
	distance := math.Hypot(location.X-result.Location.X, location.Y-result.Location.Y)
	result.Distance = &distance
	return result
}

func decodeSituation(code int32, owner *int64, game Game) (*Situation, bool) {
	if code < 0 || code > maxSituationCode {
		return nil, false
	}
	homeGoalie := code % decimalBase
	homeSkaters := code / decimalBase % decimalBase
	awaySkaters := code / (decimalBase * decimalBase) % decimalBase
	awayGoalie := code / (decimalBase * decimalBase * decimalBase)
	if homeGoalie > 1 || awayGoalie > 1 || homeSkaters < minSkaters || homeSkaters > maxSkaters ||
		awaySkaters < minSkaters || awaySkaters > maxSkaters ||
		homeSkaters+homeGoalie > maxPlayers || awaySkaters+awayGoalie > maxPlayers {
		return nil, false
	}
	if owner == nil || (*owner != game.HomeTeamID && *owner != game.AwayTeamID) {
		return nil, true
	}
	s := &Situation{Code: code, ShootingSkaters: homeSkaters, DefendingSkaters: awaySkaters,
		ShootingGoaliePresent: homeGoalie == 1, EmptyNet: awayGoalie == 0, Strength: StrengthEven}
	if *owner == game.AwayTeamID {
		s.ShootingSkaters, s.DefendingSkaters = awaySkaters, homeSkaters
		s.ShootingGoaliePresent, s.EmptyNet = awayGoalie == 1, homeGoalie == 0
	}
	if s.ShootingSkaters > s.DefendingSkaters {
		s.Strength = StrengthPowerPlay
	}
	if s.ShootingSkaters < s.DefendingSkaters {
		s.Strength = StrengthShortHanded
	}
	if !s.ShootingGoaliePresent {
		s.Strength = StrengthExtraAttacker
	}
	if s.EmptyNet {
		s.Strength = StrengthEmptyNet
	}
	return s, true
}

func clone[T any](value *T) *T {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
