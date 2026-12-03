package nex

import (
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	nex "github.com/PretendoNetwork/nex-go/v2"
	"github.com/PretendoNetwork/nex-go/v2/types"
	common_globals "github.com/PretendoNetwork/nex-protocols-common-go/v2/globals"
	notifications "github.com/PretendoNetwork/nex-protocols-go/v2/notifications"
	notifications_types "github.com/PretendoNetwork/nex-protocols-go/v2/notifications/types"
	service_item "github.com/PretendoNetwork/nex-protocols-go/v2/service-item/wii-sports-club"
	si "github.com/PretendoNetwork/nex-protocols-go/v2/service-item/wii-sports-club/types"

	"github.com/Protarium-Network/wii-sports-club-nex/database"
)

// ServiceItem (0x77, "Wii Sports Club" variant) is the game's eShop / ticket
// protocol. RPX analysis (S_PLUS1.rpx, TicketSeq / CheckPaid24hTicketDeadline):
// before online play the game calls GetServiceItemRight, walks every
// ServiceItemRightInfo -> AccountRight, keeps the largest limitationValue among
// rights whose limitationType is 1, and treats it as the paid-24h-ticket
// deadline ("24hTicket found."). Without that the TicketSeq state machine sends
// the player to the eShop ("TrialEntry" / "EshopRecommend") instead of letting
// the online match start. This server has no shop, so every account always owns
// a valid 24-hour ticket (renewed on each query) and every purchase is refused.
//
// Request/Response method pairs are an async pattern (Request returns a
// requestID, Response takes it). Nothing needs to be kept between the two
// except the reference ID of a right request.

var serviceItemRequestID atomic.Uint32

const (
	limitationTypeTimeLimit = 1
	ticketLifetime          = 24 * time.Hour
)

var (
	rightRefIDs   = map[uint32]string{}
	rightRefIDsMu sync.Mutex
)

func eshopOK() si.ServiceItemEShopResponse {
	r := si.NewServiceItemEShopResponse()
	r.HTTPStatus = types.NewUInt32(200)
	r.ErrorCode = types.NewUInt32(0)
	r.CorrelationID = types.NewString("")
	return r
}

func eshopRefused() si.ServiceItemEShopResponse {
	r := si.NewServiceItemEShopResponse()
	r.HTTPStatus = types.NewUInt32(403)
	r.ErrorCode = types.NewUInt32(1)
	r.CorrelationID = types.NewString("")
	return r
}

func zeroAmount() si.ServiceItemAmount {
	a := si.NewServiceItemAmount()
	a.FormattedAmount = types.NewString("0.00")
	a.Currency = types.NewString("EUR")
	a.RawValue = types.NewString("0")
	return a
}

// siReply builds the RMC success response for a method of this protocol.
func siReply(packet nex.PacketInterface, callID uint32, method uint32, write func(out *nex.ByteStreamOut)) (*nex.RMCMessage, *nex.Error) {
	endpoint := packet.Sender().Endpoint()
	stream := nex.NewByteStreamOut(endpoint.LibraryVersions(), endpoint.ByteStreamSettings())
	if write != nil {
		write(stream)
	}
	msg := nex.NewRMCSuccess(endpoint, stream.Bytes())
	msg.ProtocolID = service_item.ProtocolID
	msg.MethodID = method
	msg.CallID = callID
	return msg, nil
}

func nextRequestID() types.UInt32 { return types.NewUInt32(serviceItemRequestID.Add(1)) }

// requestReply answers a *Request method with a fresh request ID and then sends
// the ServiceItemRequestCompleted notification for it.
func requestReply(packet nex.PacketInterface, callID uint32, method uint32) (*nex.RMCMessage, *nex.Error) {
	id := nextRequestID()
	notifyRequestCompleted(packet, id)
	return siReply(packet, callID, method, func(out *nex.ByteStreamOut) { id.WriteTo(out) })
}

// notifyRequestCompleted tells the client that the request with this ID is done.
// After a *Request reply the client waits for this notification (category 115,
// Param1 = request ID) before it calls the matching *Response method. Without it
// a real Wii U (system 5.5.5U, game v112) waited about a minute in
// GetServiceItemRight and showed 106-0112. It is sent shortly after the reply so
// the client already knows the request ID when it arrives.
func notifyRequestCompleted(packet nex.PacketInterface, requestID types.UInt32) {
	connection := packet.Sender()
	endpoint, ok := connection.Endpoint().(*nex.PRUDPEndPoint)
	if !ok {
		return
	}
	pid := connection.PID()

	event := notifications_types.NewNotificationEvent()
	event.PIDSource = pid
	event.Type = types.NewUInt32(notifications.BuildNotificationType(notifications.NotificationCategories.ServiceItemRequestCompleted, notifications.NotificationSubTypes.ServiceItemRequestCompleted.None))
	event.Param1 = requestID
	event.Param2 = types.NewUInt32(1)

	go func() {
		time.Sleep(50 * time.Millisecond)
		common_globals.SendNotificationEvent(endpoint, event, []uint64{uint64(pid)})
	}()
}

func registerServiceItem(endpoint *nex.PRUDPEndPoint) {
	p := service_item.NewProtocol(endpoint)
	endpoint.RegisterServiceProtocol(p)

	p.Hello = func(err error, packet nex.PacketInterface, callID uint32, name types.String) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodHello, func(out *nex.ByteStreamOut) {
			types.NewString("Hello " + string(name)).WriteTo(out)
		})
	}

	p.HTTPGetRequest = func(err error, packet nex.PacketInterface, callID uint32, url si.ServiceItemHTTPGetParam) (*nex.RMCMessage, *nex.Error) {
		return requestReply(packet, callID, service_item.MethodHTTPGetRequest)
	}
	p.HTTPGetResponse = func(err error, packet nex.PacketInterface, callID uint32, requestID types.UInt32) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodHTTPGetResponse, func(out *nex.ByteStreamOut) {
			r := si.NewServiceItemHTTPGetResponse()
			r.Response = types.NewQBuffer(nil)
			r.WriteTo(out)
		})
	}

	p.PurchaseServiceItemRequest = func(err error, packet nex.PacketInterface, callID uint32, param si.ServiceItemPurchaseServiceItemParam) (*nex.RMCMessage, *nex.Error) {
		return requestReply(packet, callID, service_item.MethodPurchaseServiceItemRequest)
	}
	p.PurchaseServiceItemResponse = func(err error, packet nex.PacketInterface, callID uint32, requestID types.UInt32) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodPurchaseServiceItemResponse, func(out *nex.ByteStreamOut) {
			r := si.NewServiceItemPurchaseServiceItemResponse()
			r.ServiceItemEShopResponse = eshopRefused()
			r.NullablePurchaceInfo = types.NewList[si.ServiceItemPurchaceInfo]()
			r.WriteTo(out)
		})
	}

	p.ListServiceItemRequest = func(err error, packet nex.PacketInterface, callID uint32, param si.ServiceItemListServiceItemParam) (*nex.RMCMessage, *nex.Error) {
		return requestReply(packet, callID, service_item.MethodListServiceItemRequest)
	}
	p.ListServiceItemResponse = func(err error, packet nex.PacketInterface, callID uint32, requestID types.UInt32) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodListServiceItemResponse, func(out *nex.ByteStreamOut) {
			catalog := si.NewServiceItemCatalog()
			catalog.ListItems = types.NewList[si.ServiceItemListItem]()
			r := si.NewServiceItemListServiceItemResponse()
			r.ServiceItemEShopResponse = eshopOK()
			r.NullableCatalog = types.NewList[si.ServiceItemCatalog]()
			r.NullableCatalog = append(r.NullableCatalog, catalog)
			r.WriteTo(out)
		})
	}

	p.GetBalanceRequest = func(err error, packet nex.PacketInterface, callID uint32, param si.ServiceItemGetBalanceParam) (*nex.RMCMessage, *nex.Error) {
		return requestReply(packet, callID, service_item.MethodGetBalanceRequest)
	}
	p.GetBalanceResponse = func(err error, packet nex.PacketInterface, callID uint32, requestID types.UInt32) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodGetBalanceResponse, func(out *nex.ByteStreamOut) {
			r := si.NewServiceItemGetBalanceResponse()
			r.ServiceItemEShopResponse = eshopOK()
			r.NullableBalance = types.NewList[si.ServiceItemAmount]()
			r.NullableBalance = append(r.NullableBalance, zeroAmount())
			r.WriteTo(out)
		})
	}

	p.GetPrepurchaseInfoRequest = func(err error, packet nex.PacketInterface, callID uint32, param si.ServiceItemGetPrepurchaseInfoParam) (*nex.RMCMessage, *nex.Error) {
		return requestReply(packet, callID, service_item.MethodGetPrepurchaseInfoRequest)
	}
	p.GetPrepurchaseInfoResponse = func(err error, packet nex.PacketInterface, callID uint32, requestID types.UInt32) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodGetPrepurchaseInfoResponse, func(out *nex.ByteStreamOut) {
			r := si.NewServiceItemGetPrepurchaseInfoResponse()
			r.ServiceItemEShopResponse = eshopRefused()
			r.NullablePrepurchaseInfo = types.NewList[si.ServiceItemPrepurchaseInfo]()
			r.WriteTo(out)
		})
	}

	// The one that matters: always grant a valid paid-24h-ticket right.
	//
	// Console evidence (2026-10-11): a console that needs the right sends
	// GetServiceItemRightRequest (0x0C) and then NEVER polls ...Response (0x0D);
	// it blocks the whole login for exactly 60 s and moves on without a ticket.
	// What the client really waits for is not known, so the Request reply is
	// varied per call (PN_WIISPORTSCLUB_SI_VARIANT, default "auto" rotates) and
	// each outcome is logged with the delay before the client's next call.
	buildRight := func(packet nex.PacketInterface, ref string) si.ServiceItemGetServiceItemRightResponse {
		deadline := uint32(time.Now().Add(ticketLifetime).Unix())
		limitation := si.NewServiceItemLimitation()
		limitation.LimitationType = types.NewUInt32(limitationTypeTimeLimit)
		limitation.LimitationValue = types.NewUInt32(deadline)

		right := si.NewServiceItemAccountRight()
		right.PID = packet.Sender().PID()
		right.Limitation = limitation

		info := si.NewServiceItemRightInfo()
		info.ReferenceID = types.NewString(ref)
		info.AccountRights = types.NewList[si.ServiceItemAccountRight]()
		info.AccountRights = append(info.AccountRights, right)

		infos := si.NewServiceItemRightInfos()
		infos.RightInfos = types.NewList[si.ServiceItemRightInfo]()
		infos.RightInfos = append(infos.RightInfos, info)

		r := si.NewServiceItemGetServiceItemRightResponse()
		r.ServiceItemEShopResponse = eshopOK()
		r.NullableRightInfos = types.NewList[si.ServiceItemRightInfos]()
		r.NullableRightInfos = append(r.NullableRightInfos, infos)
		return r
	}
	var rightCalls atomic.Uint32
	p.GetServiceItemRightRequest = func(err error, packet nex.PacketInterface, callID uint32, param si.ServiceItemGetServiceItemRightParam) (*nex.RMCMessage, *nex.Error) {
		n := rightCalls.Add(1)
		variant := os.Getenv("PN_WIISPORTSCLUB_SI_VARIANT")
		if variant == "" || variant == "auto" {
			variant = [...]string{"id1", "id0", "struct", "bigid"}[(n-1)%4]
		}
		id := nextRequestID()
		switch variant {
		case "id0":
			id = types.NewUInt32(0)
		case "bigid":
			id = types.NewUInt32(0x10000000 + uint32(id))
		}
		rightRefIDsMu.Lock()
		rightRefIDs[uint32(id)] = string(param.ReferenceID)
		rightRefIDsMu.Unlock()
		fmt.Printf("[ServiceItem] GetServiceItemRight call#%d variant=%s pid=%d referenceId=%q titleId=%q requestId=%d\n",
			n, variant, uint64(packet.Sender().PID()), string(param.ReferenceID), string(param.TitleID), uint32(id))
		if variant != "struct" {
			notifyRequestCompleted(packet, id)
		}
		return siReply(packet, callID, service_item.MethodGetServiceItemRightRequest, func(out *nex.ByteStreamOut) {
			if variant == "struct" {
				buildRight(packet, string(param.ReferenceID)).WriteTo(out)
				return
			}
			id.WriteTo(out)
		})
	}
	p.GetServiceItemRightResponse = func(err error, packet nex.PacketInterface, callID uint32, requestID types.UInt32) (*nex.RMCMessage, *nex.Error) {
		rightRefIDsMu.Lock()
		ref := rightRefIDs[uint32(requestID)]
		delete(rightRefIDs, uint32(requestID))
		rightRefIDsMu.Unlock()
		fmt.Printf("[ServiceItem] GetServiceItemRightResponse (poll) pid=%d requestId=%d referenceId=%q\n",
			uint64(packet.Sender().PID()), uint32(requestID), ref)
		return siReply(packet, callID, service_item.MethodGetServiceItemRightResponse, func(out *nex.ByteStreamOut) {
			buildRight(packet, ref).WriteTo(out)
		})
	}

	p.GetPurchaseHistoryRequest = func(err error, packet nex.PacketInterface, callID uint32, param si.ServiceItemGetPurchaseHistoryParam) (*nex.RMCMessage, *nex.Error) {
		return requestReply(packet, callID, service_item.MethodGetPurchaseHistoryRequest)
	}
	p.GetPurchaseHistoryResponse = func(err error, packet nex.PacketInterface, callID uint32, requestID types.UInt32) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodGetPurchaseHistoryResponse, func(out *nex.ByteStreamOut) {
			h := si.NewServiceItemPurchaseHistory()
			h.Transactions = types.NewList[si.ServiceItemTransaction]()
			r := si.NewServiceItemGetPurchaseHistoryResponse()
			r.ServiceItemEShopResponse = eshopOK()
			r.NullablePurchaseHistory = types.NewList[si.ServiceItemPurchaseHistory]()
			r.NullablePurchaseHistory = append(r.NullablePurchaseHistory, h)
			r.WriteTo(out)
		})
	}

	p.GetNotice = func(err error, packet nex.PacketInterface, callID uint32, param si.ServiceItemGetNoticeParam) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodGetNotice, func(out *nex.ByteStreamOut) {
			n := si.NewServiceItemNotice()
			n.ParamString = types.NewString("")
			n.ParamBinary = types.NewQBuffer(nil)
			n.WriteTo(out)
		})
	}

	// Entry tickets / events (challenge feature): none to give.
	p.UpdateAndGetTicketInfo = func(err error, packet nex.PacketInterface, callID uint32, force types.Bool) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodUpdateAndGetTicketInfo, func(out *nex.ByteStreamOut) {
			types.NewList[si.ServiceItemTicketInfo]().WriteTo(out)
			types.NewList[si.ServiceItemEvent]().WriteTo(out)
		})
	}

	p.LoadUserInfo = func(err error, packet nex.PacketInterface, callID uint32) (*nex.RMCMessage, *nex.Error) {
		tickets, buf := database.LoadServiceItemUserInfo(uint32(packet.Sender().PID()))
		return siReply(packet, callID, service_item.MethodLoadUserInfo, func(out *nex.ByteStreamOut) {
			u := si.NewServiceItemUserInfo()
			u.NumTotalEntryTicket = types.NewUInt32(tickets)
			u.ApplicationBuffer = types.NewQBuffer(buf)
			u.WriteTo(out)
		})
	}
	p.SaveUserInfo = func(err error, packet nex.PacketInterface, callID uint32, u si.ServiceItemUserInfo) (*nex.RMCMessage, *nex.Error) {
		if e := database.SaveServiceItemUserInfo(uint32(packet.Sender().PID()), uint32(u.NumTotalEntryTicket), []byte(u.ApplicationBuffer)); e != nil {
			fmt.Printf("[ServiceItem] SaveUserInfo pid=%d: %v\n", uint64(packet.Sender().PID()), e)
		}
		return siReply(packet, callID, service_item.MethodSaveUserInfo, nil)
	}
	p.StartChallenge = func(err error, packet nex.PacketInterface, callID uint32, param si.ServiceItemStartChallengeParam) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodStartChallenge, nil)
	}
	p.EndChallenge = func(err error, packet nex.PacketInterface, callID uint32, param si.ServiceItemEndChallengeParam) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodEndChallenge, nil)
	}
	p.RequestTicketRestoration = func(err error, packet nex.PacketInterface, callID uint32, param si.ServiceItemRequestTicketRestorationParam) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodRequestTicketRestoration, nil)
	}
}
