from itertools import combinations
from statistics import median

_MAX_ERROR = 100.0
_MAX_SLOPE = 0.00065


def _theil_sen(history):
    slopes = []
    for (t1, m1), (t2, m2) in combinations(history, 2):
        if t2-t1 > 30000:
            slopes.append(((m2 - t2) - (m1 - t1)) / (t2 - t1))
    if not slopes:
        return 0.0
    slope = median(slopes)
    if slope > _MAX_SLOPE:
        return _MAX_SLOPE
    if slope < -_MAX_SLOPE:
        return -_MAX_SLOPE
    return slope


def predict(history, t):
    if not history:
        return t
    past = [item for item in history if item[0] <= t]
    if not past:
        return t
    anchor_t = median([a for a,b in past[-5:]])
    offset = median([measured - nominal for nominal, measured in past[-5:]])
    slope = _theil_sen(past[-7:])
    return t + offset + slope * (t - anchor_t)


def update(history, t, measured):
    if abs(measured - predict(history, t)) <= _MAX_ERROR:
        history.append((t, measured))
