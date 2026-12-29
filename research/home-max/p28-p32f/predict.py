SERIES_A = "A"
SERIES_B = "B"

CLOCK_A_FIRST_FUTURE_MS = 60_050
CLOCK_A_PERIOD_MS = 60_050

CLOCK_B_FIRST_FUTURE_MS = 59_950
CLOCK_B_PERIOD_MS = 120_050

def predict(anchor, limit):
    if anchor is None or limit is None:
        return

    a_ms = anchor + CLOCK_A_FIRST_FUTURE_MS
    b_ms = anchor + CLOCK_B_FIRST_FUTURE_MS

    while a_ms <= limit or b_ms <= limit:
        if b_ms <= limit and (
            a_ms > limit or (b_ms, SERIES_B) < (a_ms, SERIES_A)
        ):
            yield (b_ms, SERIES_B)
            b_ms += CLOCK_B_PERIOD_MS
        else:
            yield (a_ms, SERIES_A)
            a_ms += CLOCK_A_PERIOD_MS


def reserve(t, event, budget):
    return min(budget,max(0,budget-.02*max(event-160-t,t-event-300,0)))
