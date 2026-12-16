package main

import notifysmtp "github.com/haozing/ploykit/notify/adapters/email/smtp"

// exampleMailTemplates is the English copy set shared by every real email
// channel (UP-7 seam: per-product copy). One Templates value drives both the
// SMTP and the Resend adapter — notifysmtp.Templates is a mailtpl.Templates
// alias, so both channels compile the same copy (single source of copy).
func exampleMailTemplates() notifysmtp.Templates {
	return notifysmtp.Templates{
		LoginCode: notifysmtp.Template{
			Subject: "Your sign-in code",
			Body:    "Your sign-in code is {{.Code}}.\n\nIf you did not request it, you can ignore this email.",
		},
		Invite: notifysmtp.Template{
			Subject: "Workspace invitation",
			Body:    "You have been invited to join workspace \"{{.Workspace}}\".\n\nInvitation reference: {{.InvitationID}}",
		},
		PasswordReset: notifysmtp.Template{
			Subject: "Reset your password",
			Body:    "Open the link below to reset your password (it expires; ignore this email if it wasn't you):\n{{.Link}}",
		},
		EmailVerification: notifysmtp.Template{
			Subject: "Verify your email",
			Body:    "Open the link below to verify your email:\n{{.Link}}",
		},
	}
}
