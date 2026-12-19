package nex

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	nex "github.com/PretendoNetwork/nex-go/v2"
	"github.com/PretendoNetwork/nex-go/v2/types"
	common_globals "github.com/PretendoNetwork/nex-protocols-common-go/v2/globals"
	notifications "github.com/PretendoNetwork/nex-protocols-go/v2/notifications/types"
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

type rightRequest struct {
	connection  *nex.PRUDPConnection
	referenceID string
}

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

func registerServiceItem(endpoint *nex.PRUDPEndPoint) {
	p := service_item.NewProtocol(endpoint)
	endpoint.RegisterServiceProtocol(p)

	p.Hello = func(err error, packet nex.PacketInterface, callID uint32, name types.String) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodHello, func(out *nex.ByteStreamOut) {
			types.NewString("Hello " + string(name)).WriteTo(out)
		})
	}

	p.HTTPGetRequest = func(err error, packet nex.PacketInterface, callID uint32, url si.ServiceItemHTTPGetParam) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodHTTPGetRequest, func(out *nex.ByteStreamOut) { nextRequestID().WriteTo(out) })
	}
	p.HTTPGetResponse = func(err error, packet nex.PacketInterface, callID uint32, requestID types.UInt32) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodHTTPGetResponse, func(out *nex.ByteStreamOut) {
			r := si.NewServiceItemHTTPGetResponse()
			r.Response = types.NewQBuffer(nil)
			r.WriteTo(out)
		})
	}

	p.PurchaseServiceItemRequest = func(err error, packet nex.PacketInterface, callID uint32, param si.ServiceItemPurchaseServiceItemParam) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodPurchaseServiceItemRequest, func(out *nex.ByteStreamOut) { nextRequestID().WriteTo(out) })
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
		return siReply(packet, callID, service_item.MethodListServiceItemRequest, func(out *nex.ByteStreamOut) { nextRequestID().WriteTo(out) })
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
		return siReply(packet, callID, service_item.MethodGetBalanceRequest, func(out *nex.ByteStreamOut) { nextRequestID().WriteTo(out) })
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
		return siReply(packet, callID, service_item.MethodGetPrepurchaseInfoRequest, func(out *nex.ByteStreamOut) { nextRequestID().WriteTo(out) })
	}
	p.GetPrepurchaseInfoResponse = func(err error, packet nex.PacketInterface, callID uint32, requestID types.UInt32) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodGetPrepurchaseInfoResponse, func(out *nex.ByteStreamOut) {
			r := si.NewServiceItemGetPrepurchaseInfoResponse()
			r.ServiceItemEShopResponse = eshopRefused()
			r.NullablePrepurchaseInfo = types.NewList[si.ServiceItemPrepurchaseInfo]()
			r.WriteTo(out)
		})
	}

	// The binary waits for NotificationEvent category 115, subtype 0,
	// before it calls the response method (S_PLUS1.rpx 0x025e8c3c).
	const rightReadyEvent = 115000
	var mu sync.Mutex
	pending := map[types.UInt32]rightRequest{}
	type incomingRequest struct {
		connection *nex.PRUDPConnection
		callID     uint32
	}
	ready := map[incomingRequest]types.UInt32{}
	endpoint.OnConnectionEnded(func(connection *nex.PRUDPConnection) {
		mu.Lock()
		defer mu.Unlock()
		for id, request := range pending {
			if request.connection == connection {
				delete(pending, id)
			}
		}
	})
	endpoint.OnData(func(packet nex.PacketInterface) {
		message := packet.RMCMessage()
		if message == nil || !message.IsRequest || message.ProtocolID != service_item.ProtocolID ||
			message.MethodID != service_item.MethodGetServiceItemRightRequest {
			return
		}
		connection := packet.Sender().(*nex.PRUDPConnection)
		key := incomingRequest{connection, message.CallID}
		mu.Lock()
		id, ok := ready[key]
		delete(ready, key)
		mu.Unlock()
		if !ok {
			return
		}
		// The game installs its listener when it processes the ID reply.
		// Sending in the same burst can deliver the event before that job runs.
		time.AfterFunc(500*time.Millisecond, func() {
			connection.Lock()
			defer connection.Unlock()
			mu.Lock()
			_, active := pending[id]
			mu.Unlock()
			if !active || connection.ConnectionState != nex.StateConnected {
				return
			}
			event := notifications.NewNotificationEvent()
			event.Type = rightReadyEvent
			event.Param1 = id
			// The v112 client copies the notification into the rights job and
			// checks Param2 before asking for the result. Zero reports an
			// eShop HTTP failure. The local lookup completed successfully.
			event.Param2 = 200
			common_globals.SendNotificationToConnection(endpoint, event, connection)
		})
	})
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
	p.GetServiceItemRightRequest = func(err error, packet nex.PacketInterface, callID uint32, param si.ServiceItemGetServiceItemRightParam) (*nex.RMCMessage, *nex.Error) {
		if err != nil {
			fmt.Printf("[ServiceItem] GetServiceItemRight decode failed peer=%s call=%d: %v\n", packet.Sender().Address(), callID, err)
			return nil, nex.NewError(nex.ResultCodes.Core.InvalidArgument, "invalid GetServiceItemRight parameters")
		}
		id := nextRequestID()
		connection := packet.Sender().(*nex.PRUDPConnection)
		mu.Lock()
		pending[id] = rightRequest{connection, string(param.ReferenceID)}
		ready[incomingRequest{connection, callID}] = id
		mu.Unlock()
		fmt.Printf("[ServiceItem] GetServiceItemRight peer=%s call=%d requestId=%d\n", connection.Address(), callID, id)
		return siReply(packet, callID, service_item.MethodGetServiceItemRightRequest, func(out *nex.ByteStreamOut) {
			id.WriteTo(out)
		})
	}

	p.GetServiceItemRightResponse = func(err error, packet nex.PacketInterface, callID uint32, requestID types.UInt32) (*nex.RMCMessage, *nex.Error) {
		if err != nil {
			fmt.Printf("[ServiceItem] GetServiceItemRightResponse decode failed peer=%s call=%d: %v\n", packet.Sender().Address(), callID, err)
			return nil, nex.NewError(nex.ResultCodes.Core.InvalidArgument, "invalid ServiceItem request ID")
		}
		mu.Lock()
		request, ok := pending[requestID]
		if ok && request.connection == packet.Sender() {
			delete(pending, requestID)
		} else {
			ok = false
		}
		mu.Unlock()
		if !ok {
			return nil, nex.NewError(nex.ResultCodes.Core.InvalidArgument, "unknown ServiceItem request ID")
		}
		fmt.Printf("[ServiceItem] GetServiceItemRightResponse peer=%s requestId=%d\n", packet.Sender().Address(), requestID)

		return siReply(packet, callID, service_item.MethodGetServiceItemRightResponse, func(out *nex.ByteStreamOut) {
			buildRight(packet, request.referenceID).WriteTo(out)
		})
	}

	p.GetPurchaseHistoryRequest = func(err error, packet nex.PacketInterface, callID uint32, param si.ServiceItemGetPurchaseHistoryParam) (*nex.RMCMessage, *nex.Error) {
		return siReply(packet, callID, service_item.MethodGetPurchaseHistoryRequest, func(out *nex.ByteStreamOut) { nextRequestID().WriteTo(out) })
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
