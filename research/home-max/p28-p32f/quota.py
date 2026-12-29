def quota(peak, base):
    debt = peak - 63.0
    if debt <= 30.0:
        margin = 5.0
    elif debt >= 60.0:
        margin = 2.0
    else:
        margin = 5.0 - 3.0 * (debt - 30.0) / 30.0
    goal = debt - margin
    upper = max(0.0, base + debt - 55.0)
    return max(0.0, min(goal, upper))
