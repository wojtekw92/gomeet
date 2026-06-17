package booking

import (
	"fmt"
	"time"
)

type BookingSlotRequest struct {
	Slots   SlotRequest
	StartAt time.Time
}

func ValidateBookingSlot(req BookingSlotRequest) (Slot, error) {
	slots, err := GenerateSlots(req.Slots)
	if err != nil {
		return Slot{}, fmt.Errorf("generate slots: %w", err)
	}

	for _, slot := range slots {
		if slot.Start.Equal(req.StartAt) {
			return slot, nil
		}
	}

	return Slot{}, fmt.Errorf("slot is not available")
}
