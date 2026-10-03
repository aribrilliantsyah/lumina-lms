# Custom certificate templates

Every certificate in Lumina is rendered from a template and downloaded as a PDF. Lumina ships with a standard template called **Certificate**, and you can add your own designs.

## The standard template

The built-in **Certificate** template prints, on an A4 landscape page:

- your **Brand Logo** and **Brand Name** (set in **Settings → Customization → Branding**)
- the learner's full name
- the course title and the issue date
- the evaluator's name, or the course instructors if there was no evaluator

You can change the logo and name it shows without writing a template. Update them under **Branding** and every certificate downloaded after that picks up the change.

## Choosing a template

A template is chosen whenever a certificate is issued by hand:

- In an evaluation, on the **Certification** tab, use the **Template** field.
- In **Generate Certificates** for a batch, use the **Template** field.

Completion certificates that a learner creates with **Get Certificate** always use the standard **Certificate** template. See [Issue a certificate](/docs/issue-a-certificate).

## Writing a custom template

A template is an HTML body plus optional CSS. The HTML uses a Jinja-style syntax: `{{ value }}` to print a value and `{% if %}` / `{% for %}` blocks for logic. These values are available:

| Value | Contents |
| --- | --- |
| `member.full_name` | Learner's full name |
| `course.title` | Course title |
| `course.image` | Course thumbnail URL |
| `issue_date` | Formatted issue date |
| `instructors` | List of instructor names |
| `logo` | Brand logo |
| `brand_name` | Brand name |
| `doc.evaluator_name` | Evaluator's name, if any |
| `doc.expiry_date` | Expiry date, if any |
| `doc.batch_title` | Batch title, if any |

A minimal example:

```html
<div class="certificate">
  <img src="{{ logo }}" height="48"> {{ brand_name }}
  <h1>{{ member.full_name }}</h1>
  <p>has completed {{ course.title }} on {{ issue_date }}.</p>
</div>
```

The page is A4 landscape with no margins. Set any spacing in your CSS.

## Adding a template to your site

Custom templates cannot yet be created from the Lumina interface. Your server administrator adds them as template records for **LMS Certificate**, with the HTML and CSS above. Once added, the template appears in every **Template** field.

## Tips

- Test with a real certificate. A template with a syntax error stops the PDF from being created, and the error names the template.
- PDFs are produced on the server with headless Chrome/Chromium or wkhtmltopdf, so one of them must be installed there.
- Load web fonts with a `<link>` tag at the top of the HTML, as the standard template does.
