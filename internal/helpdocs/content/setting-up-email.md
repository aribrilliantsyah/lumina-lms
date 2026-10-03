# Setting up email

Lumina sends email for signup confirmations, password resets, enrolment notices, batch announcements, payment reminders and certificates. None of these go out until you connect an outgoing email account.

## How sending works

Outgoing mail is queued first and then delivered in the background about every 30 seconds, so a message can take up to half a minute to arrive. If no outgoing account is set up, messages stay in the queue and are sent once one is configured.

## Step 1: Add an email account

1. Click your name at the bottom of the sidebar and choose **Settings**.
2. Under **Communication**, open **Email Accounts**.
3. Click **New** and choose your provider:
   - **GMail** or **Outlook.com**: requires two-factor authentication on the mailbox and an app-specific password. Your normal password will not work.
   - **Sendgrid**, **SparkPost**, **Yahoo Mail** or **Yandex.Mail**.
   - **Custom**: any SMTP server (plus IMAP/POP3 if you also want incoming mail).
4. Fill in **Account name** (for example "Support"), **Email ID** and **Password**.
5. For **Custom**, also fill in:
   - **Outgoing server** and **Outgoing port** (usually 587, or 465 with **Outgoing over SSL** on)
   - **Login**, if it differs from the email ID
   - **Incoming server**, **Incoming port**, **Use IMAP** and **Incoming over SSL**, if you enable incoming mail
6. Under **Incoming & Outgoing**, turn on **Enable Outgoing**. Turn on **Enable Incoming** only if you want replies pulled into Lumina.
7. Click **Save**. Lumina checks the credentials and shows an error if it cannot log in.

## Step 2: Make it the default sender

1. Under **Communication**, open **General**.
2. In **Default Settings**, set **Default Outgoing** to the account you just added.

All site mail is sent from this account. In the Email Accounts list it is marked **Default Sending**.

## Alternative: server configuration

If you prefer not to store mail credentials in the app, your server administrator can set these values in the server's `.env` file and restart Lumina:

```
LMS_SMTP_HOST=smtp.example.com
LMS_SMTP_PORT=587
LMS_SMTP_USER=...
LMS_SMTP_PASSWORD=...
LMS_SMTP_FROM=Lumina <noreply@example.com>
```

These are used only when no default outgoing account exists in Settings. An account configured in the app always takes priority.

## Customise the messages

- **Communication → Email Template**: create reusable templates.
- **Communication → General → Email Templates**: choose a **Batch Confirmation Template** and **Certificate Email Template**.
- A batch can use its own **Enrollment Confirmation Email Template** in its settings.

## Troubleshooting

- **No emails arrive**: check that an account has **Enable Outgoing** on and is selected as **Default Outgoing**, then wait 30 seconds.
- **Gmail or Outlook login fails**: use an app password, not your account password.
